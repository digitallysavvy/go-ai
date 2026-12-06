package anthropic

import (
	"fmt"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"reflect"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// providerToolBetas maps Anthropic provider tool IDs to the beta flag the TS
// prepareTools adds for them (anthropic-prepare-tools.ts).
var providerToolBetas = map[string]string{
	"anthropic.code_execution_20250522": BetaHeaderCodeExecution20250522,
	"anthropic.code_execution_20250825": BetaHeaderCodeExecution20250825,
	"anthropic.computer_20241022":       BetaHeaderComputerUse20241022,
	"anthropic.computer_20250124":       BetaHeaderComputerUse20250124,
	"anthropic.computer_20251124":       BetaHeaderComputerUse20251124,
	"anthropic.text_editor_20241022":    BetaHeaderComputerUse20241022,
	"anthropic.text_editor_20250124":    BetaHeaderComputerUse20250124,
	"anthropic.text_editor_20250429":    BetaHeaderComputerUse20250124,
	"anthropic.bash_20241022":           BetaHeaderComputerUse20241022,
	"anthropic.bash_20250124":           BetaHeaderComputerUse20250124,
	"anthropic.memory_20250818":         BetaHeaderContextManagement,
	"anthropic.web_fetch_20250910":      BetaHeaderWebFetch20250910,
	"anthropic.web_fetch_20260209":      BetaHeaderWebTools20260209,
	"anthropic.web_search_20260209":     BetaHeaderWebTools20260209,
	"anthropic.advisor_20260301":        BetaHeaderAdvisorTool,
}

// ProviderToolBeta returns the anthropic-beta flag a provider-defined tool
// (e.g. "anthropic.computer_20250124") requires, if any. Hosts that forward
// Anthropic tools through another transport (Amazon Bedrock) use it to build
// the equivalent anthropic_beta list.
func ProviderToolBeta(toolName string) (string, bool) {
	b, ok := providerToolBetas[toolName]
	return b, ok
}

// BetaHeaderStructuredOutputs is added for function tools when the model
// supports native structured output (strict tools).
const BetaHeaderStructuredOutputs = "structured-outputs-2025-11-13"

type prepareToolsOptions struct {
	tools []types.Tool
	// choiceTools is every tool a named tool choice may select: the inline tools
	// of the prompt and the declared tools (nil: tools).
	choiceTools []types.Tool
	toolChoice  *types.ToolChoice
	// hasInlineTools reports tools added by value in the prompt
	// (mid-conversation tool changes): the model has tools even when tools
	// is empty, so the tool choice and parallel tool use settings are still
	// sent, and tools is omitted rather than sent empty (TS hasInlineTools).
	hasInlineTools             bool
	disableParallelToolUse     *bool
	validator                  *prompt.AnthropicCacheControlValidator
	supportsStructuredOutput   bool
	supportsStrictTools        bool
	defaultEagerInputStreaming bool
	rejectsForcedToolUse       bool
}

type preparedTools struct {
	// err is a validation failure of a provider tool's arguments (TS
	// AI_TypeValidationError from validateTypes).
	err        error
	tools      []map[string]interface{}
	toolChoice map[string]interface{}
	warnings   []types.Warning
	betas      []string
}

// toolCacheControlOptions returns the tool's Anthropic provider options in
// the prompt provider-options map shape so the shared cache-control validator
// can read cacheControl from it.
func toolCacheControlOptions(t types.Tool) map[string]interface{} {
	if o := typedToolOptions(t.ProviderOptions); o != nil {
		if o.CacheControl != nil {
			return map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": o.CacheControl}}
		}
		return nil
	}
	// Any Go map type is read through its JSON form (typed-literal ruling).
	o, _ := normalizedOptionsMap(t.ProviderOptions)
	return o
}

// typedToolOptions returns the tool's *ToolOptions (or ToolOptions value)
// provider options, or nil.
func typedToolOptions(v interface{}) *ToolOptions {
	switch o := v.(type) {
	case *ToolOptions:
		return o
	case ToolOptions:
		return &o
	}
	return nil
}

func toolOptionsOf(t types.Tool) *ToolOptions {
	if o := typedToolOptions(t.ProviderOptions); o != nil {
		return o
	}
	if o, ok := normalizedOptionsMap(t.ProviderOptions); ok {
		anth, _ := o["anthropic"].(map[string]interface{})
		if anth == nil {
			return nil
		}
		out := &ToolOptions{}
		if v, ok := anth["eagerInputStreaming"].(bool); ok {
			out.EagerInputStreaming = &v
		}
		if v, ok := anth["deferLoading"].(bool); ok {
			out.DeferLoading = &v
		}
		if v, ok := anth["allowedCallers"].([]interface{}); ok {
			// A present list, even empty, is sent (TS allowedCallers != null).
			out.AllowedCallers = make([]string, 0, len(v))
			for _, c := range v {
				if s, ok := c.(string); ok {
					out.AllowedCallers = append(out.AllowedCallers, s)
				}
			}
		} else if v, ok := anth["allowedCallers"].([]string); ok {
			out.AllowedCallers = v
		}
		return out
	}
	return nil
}

// prepareTools mirrors prepareTools in anthropic-prepare-tools.ts.
func prepareTools(o prepareToolsOptions) preparedTools {
	var out preparedTools
	betaSet := map[string]bool{}
	addBeta := func(b string) {
		if !betaSet[b] {
			betaSet[b] = true
			out.betas = append(out.betas, b)
		}
	}
	if len(o.tools) == 0 && !o.hasInlineTools {
		return out
	}
	validator := o.validator
	if validator == nil {
		validator = prompt.NewAnthropicCacheControlValidator()
	}

	wire := make([]map[string]interface{}, 0, len(o.tools))
	for _, t := range o.tools {
		t, err := restoreProviderToolOptions(t)
		if err != nil {
			out.err = err
			return out
		}
		// TS selects provider tools by id; the Name is the caller's choice.
		id := ProviderToolID(t)
		if !providerutils.IsProviderToolType(t) {
			id = "" // a tool that says it is a function is never a provider tool
		}
		// Self-serializing provider tools carry their own args (advisor model,
		// max_uses, ... ) and win over the plain builtin table entry.
		if mapper, ok := t.ProviderOptions.(anthropicAPIMapper); ok && t.ProviderOptions != nil {
			if _, builtin := anthropicBuiltinToolTypes[id]; builtin {
				if v, ok := t.ProviderOptions.(interface{ Validate() error }); ok {
					if err := v.Validate(); err != nil {
						out.err = &providererrors.TypeValidationError{Field: "args", Message: err.Error(), Cause: err}
						return out
					}
				}
				wire = append(wire, mapper.ToAnthropicAPIMap())
				if b, ok := providerToolBetas[id]; ok {
					addBeta(b)
				}
				continue
			}
		}
		// Simple builtin provider tools.
		if def, ok := anthropicBuiltinToolTypes[id]; ok {
			m := map[string]interface{}{"type": def.apiType}
			if def.name != "" {
				m["name"] = def.name
			}
			if cc := validator.GetCacheControl(toolCacheControlOptions(t), "tool definition", true); cc != nil {
				m["cache_control"] = cc
			}
			if b, ok := providerToolBetas[id]; ok {
				addBeta(b)
			}
			wire = append(wire, m)
			continue
		}
		// Self-serializing provider tools.
		if mapper, ok := t.ProviderOptions.(anthropicAPIMapper); ok && t.ProviderOptions != nil {
			if v, ok := t.ProviderOptions.(interface{ Validate() error }); ok {
				if err := v.Validate(); err != nil {
					out.err = &providererrors.TypeValidationError{Field: "args", Message: err.Error(), Cause: err}
					return out
				}
			}
			wire = append(wire, mapper.ToAnthropicAPIMap())
			if b, ok := providerToolBetas[id]; ok {
				addBeta(b)
			}
			continue
		}
		if t.Type == "provider" || (strings.HasPrefix(t.Name, "anthropic.")) {
			// Anthropic function names cannot contain ".", so an
			// "anthropic.*" name is always a provider tool id; unknown ids
			// get exactly one warning, as in TS.
			out.warnings = append(out.warnings, types.Warning{Type: "unsupported", Feature: "provider-defined tool " + id})
			continue
		}

		// Function tool.
		// TS forwards the tool's inputSchema untouched (only the
		// responseFormat schema is sanitized), so do the same.
		m := map[string]interface{}{"name": t.Name, "input_schema": providerutils.ResponseFormatJSONSchemaOrdered(providerutils.ToolParametersOrEmptyObject(t.Parameters))}
		if t.Description != "" {
			m["description"] = t.Description
		}
		if cc := validator.GetCacheControl(toolCacheControlOptions(t), "tool definition", true); cc != nil {
			m["cache_control"] = cc
		}
		if err := rejectUnreadableToolOptions(t); err != nil {
			out.err = &providererrors.TypeValidationError{Field: "providerOptions.anthropic", Message: err.Error(), Cause: err}
			return out
		}
		toolOpts := toolOptionsOf(t)
		eager := o.defaultEagerInputStreaming
		if toolOpts != nil && toolOpts.EagerInputStreaming != nil {
			eager = *toolOpts.EagerInputStreaming
		}
		if eager {
			m["eager_input_streaming"] = true
		}
		// strictSet distinguishes "unset" from "explicitly false" (tri-state
		// *bool). The unsupported-strict warning only fires for strict ===
		// true (TS #22300); strict: false is silently omitted.
		strictSet := t.Strict != nil
		if !o.supportsStrictTools && strictSet && *t.Strict {
			out.warnings = append(out.warnings, types.Warning{
				Type:    "unsupported",
				Feature: "strict",
				Details: fmt.Sprintf("Tool '%s' has strict: %t, but strict mode is not supported by this provider. The strict property will be ignored.", t.Name, *t.Strict),
			})
		}
		if o.supportsStrictTools && strictSet {
			m["strict"] = *t.Strict
		}
		var allowedCallers []string
		if toolOpts != nil {
			if toolOpts.DeferLoading != nil {
				m["defer_loading"] = *toolOpts.DeferLoading
			}
			allowedCallers = toolOpts.AllowedCallers
			// TS sends allowed_callers and input_examples whenever they are
			// given (!= null), an empty list included.
			if allowedCallers != nil {
				m["allowed_callers"] = allowedCallers
			}
		}
		if t.InputExamples != nil {
			examples := make([]interface{}, len(t.InputExamples))
			for j, ex := range t.InputExamples {
				examples[j] = ex.Input
			}
			m["input_examples"] = examples
		}
		wire = append(wire, m)
		// Native final output does not require this beta; only providers
		// that also support strict tools send it (TS 4b8f00efff).
		if o.supportsStructuredOutput && o.supportsStrictTools {
			addBeta(BetaHeaderStructuredOutputs)
		}
		if t.InputExamples != nil || allowedCallers != nil {
			addBeta(BetaHeaderAdvancedToolUse)
		}
	}
	if len(o.tools) > 0 {
		out.tools = wire
	}

	disable := o.disableParallelToolUse
	withDisable := func(m map[string]interface{}) map[string]interface{} {
		if disable != nil {
			m["disable_parallel_tool_use"] = *disable
		}
		return m
	}

	if o.toolChoice == nil || o.toolChoice.Type == "" {
		if disable != nil && *disable {
			out.toolChoice = map[string]interface{}{"type": "auto", "disable_parallel_tool_use": true}
		}
		return out
	}

	switch o.toolChoice.Type {
	case types.ToolChoiceAuto:
		out.toolChoice = withDisable(map[string]interface{}{"type": "auto"})
	case types.ToolChoiceRequired:
		if o.rejectsForcedToolUse {
			out.warnings = append(out.warnings, types.Warning{
				Type:    "unsupported",
				Feature: "toolChoice",
				Details: "toolChoice 'required' is not supported with this model or thinking configuration. " +
					"Using 'auto' instead. Instruct the model to use a tool in the prompt and verify that a tool call was made.",
			})
			out.toolChoice = withDisable(map[string]interface{}{"type": "auto"})
		} else {
			out.toolChoice = withDisable(map[string]interface{}{"type": "any"})
		}
	case types.ToolChoiceNone:
		// Keep the tool definitions so server-tool history stays valid
		// (TS #22440).
		out.toolChoice = map[string]interface{}{"type": "none"}
	case types.ToolChoiceTool:
		choiceTools := o.tools
		if o.choiceTools != nil {
			choiceTools = o.choiceTools
		}
		choiceName := forcedToolWireName(choiceTools, o.toolChoice.ToolName)
		if o.rejectsForcedToolUse {
			out.warnings = append(out.warnings, types.Warning{
				Type:    "unsupported",
				Feature: "toolChoice",
				Details: fmt.Sprintf("toolChoice 'tool' is not supported with this model or thinking configuration. "+
					"Only the '%s' tool is sent with 'auto' tool choice. "+
					"Instruct the model to use the tool in the prompt and verify that a tool call was made.", o.toolChoice.ToolName),
			})
			// TS declaredTools?.filter(...): an empty result is still sent
			// as an empty list; no declared tools stays undefined.
			var filtered []map[string]interface{}
			if out.tools != nil {
				filtered = []map[string]interface{}{}
			}
			for _, w := range out.tools {
				if w["name"] == choiceName {
					filtered = append(filtered, w)
				}
			}
			out.tools = filtered
			out.toolChoice = withDisable(map[string]interface{}{"type": "auto"})
		} else {
			out.toolChoice = withDisable(map[string]interface{}{"type": "tool", "name": choiceName})
		}
	default:
		// TS exhaustive check: UnsupportedFunctionalityError
		// "tool choice type: <type>".
		out.err = prompt.ValidateToolChoiceType(o.tools, *o.toolChoice)
	}
	return out
}

// forcedToolWireName returns the tool_choice name for a forced tool choice.
// TS sends toolChoice.toolName as given, which is the tools record key and,
// for a provider tool, normally its wire name ("bash"). A Go provider tool
// that keeps the constructor's id as its Name ("anthropic.bash_20250124") is
// sent under its Anthropic wire name, so forcing it by that Name sends the
// wire name; any other name is sent unchanged.
func forcedToolWireName(tools []types.Tool, name string) string {
	// The exact name of a tool wins over the unprefixed-id spelling of another.
	for _, t := range tools {
		if id := ProviderToolID(t); t.Name == name && id == name {
			// a function tool (or a provider tool the caller named like its id)
			// is sent under its wire name when it has one, else as named
			if wire := prompt.AnthropicProviderToolName(id); wire != id {
				return wire
			}
			return name
		}
	}
	// The id without its provider prefix ("bash_20250124" for
	// anthropic.bash_20250124) selects a provider tool too (the tool choice
	// check accepts it, round 117); the API knows it by the wire name only.
	for _, t := range tools {
		id := ProviderToolID(t)
		if t.Type == types.ToolTypeProviderDefined && (id == name || func() bool { i := strings.IndexByte(id, '.'); return i >= 0 && id[i+1:] == name }()) {
			if wire := prompt.AnthropicProviderToolName(id); wire != id {
				return wire
			}
		}
	}
	return name
}

// rejectUnreadableToolOptions refuses a function tool's anthropic options map
// that holds a key toolOptionsOf does not read (allowed_callers, a misspelt
// allowedCallers) or an allowedCallers value that is not a list of strings:
// both used to be dropped, which sent the tool without the caller restriction
// (round 116).
func rejectUnreadableToolOptions(t types.Tool) error {
	if typedToolOptions(t.ProviderOptions) != nil {
		return nil
	}
	o, ok, err := normalizedOptionsMapChecked(t.ProviderOptions)
	if err != nil {
		return err
	}
	if !ok {
		// A value that cannot hold the options (a string, number, bool or
		// list) used to be ignored, which dropped allowedCallers with it
		// (round 117). Structs of other providers stay ignored.
		switch reflect.ValueOf(t.ProviderOptions).Kind() {
		case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64,
			reflect.Slice, reflect.Array:
			return fmt.Errorf("anthropic tool options must be an object")
		}
		return nil
	}
	anth, present := o["anthropic"]
	if !present || anth == nil {
		return nil
	}
	m, ok := anth.(map[string]interface{})
	if !ok {
		return fmt.Errorf("anthropic tool options must be an object")
	}
	for key, v := range m {
		switch key {
		case "cacheControl", "cache_control":
		case "eagerInputStreaming", "deferLoading":
			// toolOptionsOf reads only a bool; any other value was dropped
			// (round 117). null stays "not set" (TS ?? / != null).
			switch v.(type) {
			case nil, bool:
			default:
				return fmt.Errorf("%s must be a boolean", key)
			}
		case "allowedCallers":
			list, ok := v.([]interface{})
			if !ok {
				if _, isStrings := v.([]string); isStrings {
					continue
				}
				return fmt.Errorf("allowedCallers must be a list of strings")
			}
			for _, c := range list {
				if _, ok := c.(string); !ok {
					return fmt.Errorf("allowedCallers must be a list of strings")
				}
			}
		default:
			return fmt.Errorf("unrecognized key %q (use cacheControl, eagerInputStreaming, deferLoading or allowedCallers)", key)
		}
	}
	return nil
}
