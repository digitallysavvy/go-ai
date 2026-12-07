package telemetry

import (
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// SetStepResult fills the fields of the step-end event that TS takes from
// the StepResult it is (generate-text-events.ts GenerateTextStepEndEvent =
// StepResult): the model, the content and sources, the raw finish reason,
// the reasoning text, the static / dynamic tool call and tool result
// splits, the warnings, the request and response metadata and the steering
// messages. It leaves every other field alone (the callers keep filling
// those: ToolResults here also carries failed calls, for instance).
//
// The metadata keeps its Body: FireOnStepEnd redacts known credentials from
// it and drops it from the filtered copy (FilterEvent), and the caller's
// step result is never modified.
func (e *TelemetryStepFinishEvent) SetStepResult(s types.StepResult) {
	e.ModelProvider = s.Model.Provider
	e.ModelID = s.Model.ModelID
	e.Content = s.Content
	e.Sources = s.Sources
	e.RawFinishReason = s.RawFinishReason
	e.ReasoningText = s.ReasoningText
	e.StaticToolCalls = s.StaticToolCalls
	e.DynamicToolCalls = s.DynamicToolCalls
	e.StaticToolResults = s.StaticToolResults
	e.DynamicToolResults = s.DynamicToolResults
	e.Warnings = s.Warnings
	e.Request = s.Request
	e.Response = s.Response
	e.ExperimentalSteeringMessages = s.ExperimentalSteeringMessages
}

// SetEndFromSteps fills the fields of the generate-shaped root end event
// that TS GenerateTextEndEvent takes from the steps: stepNumber,
// rawFinishReason, reasoningText, request and response come from the final
// step, the static / dynamic splits span every step (as toolCalls and
// toolResults do), and steps and finalStep are the step results. stoppedBy
// and responseMessages are stored as given (the workflow agent's end event
// has neither). It does not touch Warnings, Content or the other fields the
// callers fill.
//
// With no steps only StoppedBy and ResponseMessages are set.
func (e *TelemetryFinishEvent) SetEndFromSteps(steps []types.StepResult, responseMessages []types.Message, stoppedBy string) {
	e.StoppedBy = stoppedBy
	e.ResponseMessages = responseMessages
	e.StaticToolCalls, e.DynamicToolCalls = nil, nil
	e.StaticToolResults, e.DynamicToolResults = nil, nil
	for _, step := range steps {
		e.StaticToolCalls = append(e.StaticToolCalls, step.StaticToolCalls...)
		e.DynamicToolCalls = append(e.DynamicToolCalls, step.DynamicToolCalls...)
		e.StaticToolResults = append(e.StaticToolResults, step.StaticToolResults...)
		e.DynamicToolResults = append(e.DynamicToolResults, step.DynamicToolResults...)
	}
	if len(steps) == 0 {
		e.Steps, e.FinalStep = nil, nil
		return
	}
	final := steps[len(steps)-1]
	e.StepNumber = final.StepNumber
	e.RawFinishReason = final.RawFinishReason
	e.ReasoningText = final.ReasoningText
	e.Request = final.Request
	e.FinalResponse = final.Response
	e.Steps = append([]types.StepResult(nil), steps...)
	e.FinalStep = &final
}

// RestrictStepContexts returns a copy of steps whose runtime context and
// tools context carry only what the call's telemetry options include: TS
// createRestrictedTelemetryDispatcher.restrictStepResult, which runs on every
// step of the root end event's `steps` (and its `finalStep`) and of the abort
// event before an integration sees them. A step's contexts are user data, so
// without IncludeRuntimeContext / IncludeToolsContext they are empty maps,
// and with them only the listed top-level keys remain. sensitiveRuntime
// (Go's SensitiveRuntimeContext call option) empties the runtime context
// whatever is included. The caller's steps are never modified; nil stays nil.
func RestrictStepContexts(steps []types.StepResult, settings *Options, sensitiveRuntime bool) []types.StepResult {
	if steps == nil {
		return nil
	}
	out := make([]types.StepResult, len(steps))
	for i := range steps {
		out[i] = restrictStepContexts(steps[i], settings, sensitiveRuntime)
	}
	return out
}

func restrictStepContexts(step types.StepResult, settings *Options, sensitiveRuntime bool) types.StepResult {
	var includeRuntime map[string]bool
	var includeTools map[string]map[string]bool
	if settings != nil {
		includeRuntime, includeTools = settings.IncludeRuntimeContext, settings.IncludeToolsContext
	}
	if sensitiveRuntime {
		includeRuntime = nil
	}
	if step.RuntimeContext != nil {
		step.RuntimeContext = includedContext(step.RuntimeContext, includeRuntime)
	}
	tools := map[string]interface{}{}
	if len(includeTools) > 0 {
		// TS filterToolsContext keeps one entry per tool, empty when
		// nothing is included for it.
		for name, toolContext := range step.ToolsContext {
			tools[name] = includedContext(toolContext, includeTools[name])
		}
	}
	step.ToolsContext = tools
	return step
}

// includedContext is TS filterIncludedContext: the top-level keys of a
// string-keyed map (or a pointer to one) that include marks true; anything
// else gives an empty map.
func includedContext(contextValue interface{}, include map[string]bool) map[string]interface{} {
	out := map[string]interface{}{}
	if len(include) == 0 || contextValue == nil {
		return out
	}
	rv := reflect.ValueOf(contextValue)
	for n := 0; rv.Kind() == reflect.Pointer && !rv.IsNil(); n++ {
		if n >= maxPointerChain { // type P *P: not a map
			return out
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return out
	}
	for key, enabled := range include {
		if !enabled {
			continue
		}
		if val := rv.MapIndex(reflect.ValueOf(key).Convert(rv.Type().Key())); val.IsValid() {
			out[key] = val.Interface()
		}
	}
	return out
}

// HideStepRuntimeContext empties the runtime context of Steps and FinalStep
// (the call set SensitiveRuntimeContext, as for the event's own context).
func (e *TelemetryFinishEvent) HideStepRuntimeContext() {
	if e.Steps != nil {
		steps := append([]types.StepResult(nil), e.Steps...)
		for i := range steps {
			steps[i].RuntimeContext = map[string]interface{}{}
		}
		e.Steps = steps
	}
	if e.FinalStep != nil {
		cp := *e.FinalStep
		cp.RuntimeContext = map[string]interface{}{}
		e.FinalStep = &cp
	}
}

// restrictEventStepContexts applies RestrictStepContexts to the Steps and
// FinalStep fields of an event (a struct or a pointer to one) in a copy; the
// caller's event and steps are not modified. FilterEvent calls it for every
// event, so no emit path can forget it.
func restrictEventStepContexts[E any](event E, settings *Options) E {
	v := reflect.ValueOf(&event).Elem()
	switch v.Kind() {
	case reflect.Struct:
		restrictStepFields(v, settings)
	case reflect.Pointer:
		if v.IsNil() || v.Elem().Kind() != reflect.Struct {
			return event
		}
		cp := reflect.New(v.Elem().Type())
		cp.Elem().Set(v.Elem())
		restrictStepFields(cp.Elem(), settings)
		v.Set(cp)
	}
	return event
}

// restrictStepFields restricts the Steps and FinalStep fields of an
// addressable event struct in place (the struct is the caller's copy).
func restrictStepFields(target reflect.Value, settings *Options) {
	if f := target.FieldByName("Steps"); f.IsValid() && f.CanSet() {
		if steps, ok := f.Interface().([]types.StepResult); ok && steps != nil {
			f.Set(reflect.ValueOf(RestrictStepContexts(steps, settings, false)))
		}
	}
	if f := target.FieldByName("FinalStep"); f.IsValid() && f.CanSet() {
		if step, ok := f.Interface().(*types.StepResult); ok && step != nil {
			restricted := restrictStepContexts(*step, settings, false)
			f.Set(reflect.ValueOf(&restricted))
		}
	}
}
