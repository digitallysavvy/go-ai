package ai

import (
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

func telemetryRuntimeContext(settings *TelemetrySettings, contextValue interface{}) map[string]interface{} {
	return filterIncludedContext(contextValue, settingsIncludeRuntime(settings))
}

func telemetryRuntimeContextWithSensitivity(settings *TelemetrySettings, contextValue interface{}, sensitive bool) map[string]interface{} {
	if sensitive {
		return map[string]interface{}{}
	}
	return telemetryRuntimeContext(settings, contextValue)
}

func telemetryToolsContext(settings *TelemetrySettings, toolsContext map[string]interface{}) map[string]interface{} {
	if settings == nil || len(settings.IncludeToolsContext) == 0 || len(toolsContext) == 0 {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{}, len(toolsContext))
	for toolName, toolContext := range toolsContext {
		// TS filterToolsContext keeps one entry per tool, empty when nothing
		// is included for it.
		out[toolName] = filterIncludedContext(toolContext, settings.IncludeToolsContext[toolName])
	}
	return out
}

func telemetryToolContext(settings *TelemetrySettings, toolName string, toolContext interface{}) map[string]interface{} {
	if settings == nil {
		return map[string]interface{}{}
	}
	return filterIncludedContext(toolContext, settings.IncludeToolsContext[toolName])
}

func settingsIncludeRuntime(settings *TelemetrySettings) map[string]bool {
	if settings == nil {
		return nil
	}
	return settings.IncludeRuntimeContext
}

func filterIncludedContext(contextValue interface{}, include map[string]bool) map[string]interface{} {
	if len(include) == 0 || contextValue == nil {
		return map[string]interface{}{}
	}
	source := contextAsMap(contextValue)
	if len(source) == 0 {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{})
	for key, enabled := range include {
		if !enabled {
			continue
		}
		if value, ok := source[key]; ok {
			out[key] = value
		}
	}
	return out
}

func contextAsMap(contextValue interface{}) map[string]interface{} {
	if value, ok := contextValue.(map[string]interface{}); ok {
		return value
	}
	rv := reflect.ValueOf(contextValue)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return nil
	}
	out := make(map[string]interface{}, rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		out[iter.Key().String()] = iter.Value().Interface()
	}
	return out
}

// stepErrorTelemetryEvent builds the telemetry step error event: TS
// GenerateTextStepErrorEvent is the step start event of the step that failed
// plus the error, so it carries the step's runtime context, tools context and
// previous steps restricted to what the call's telemetry settings include
// (TS createRestrictedTelemetryDispatcher.onStepError).
func stepErrorTelemetryEvent(settings *TelemetrySettings, callID string, step *OnStepStartEvent, sensitiveRuntime bool, err error) telemetry.TelemetryErrorEvent {
	e := telemetry.TelemetryErrorEvent{Settings: settings, CallID: callID, Error: err}
	if step != nil {
		e.RuntimeContext = telemetryRuntimeContextWithSensitivity(settings, step.RuntimeContext, sensitiveRuntime)
		e.ToolsContext = telemetryToolsContext(settings, step.ToolsContext)
		e.Steps = telemetry.RestrictStepContexts(step.Steps, settings, sensitiveRuntime)
	}
	return e
}
