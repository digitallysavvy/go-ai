package ai

import (
	"fmt"
	"reflect"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// DirectToolCall is the sentinel caller name permitting the model to call a
// tool directly. Mirrors the TypeScript SDK's
// DIRECT_TOOL_CALL / AI_SDK_DIRECT_TOOL_CALL constant.
const DirectToolCall = "AI_SDK_DIRECT_TOOL_CALL"

// ExperimentalToolCallers configures, per tool name, which callers may
// invoke it. Each entry is a list of caller tool names, or DirectToolCall to
// permit the model to call the tool directly. A tool name absent from this
// map is unaffected by tool-caller routing. Mirrors the TypeScript SDK's
// Experimental_ToolCallers<TOOLS>.
type ExperimentalToolCallers map[string][]string

// ResolvedToolCallers is the validated form of ExperimentalToolCallers,
// produced by ResolveToolCallerConfiguration.
type ResolvedToolCallers map[string][]string

// ResolveToolCallerConfiguration validates a raw ExperimentalToolCallers
// configuration against the available tools. It mirrors the TypeScript SDK's
// resolveToolCallerConfiguration.
func ResolveToolCallerConfiguration(tools []types.Tool, toolCallers ExperimentalToolCallers) (ResolvedToolCallers, error) {
	// TS: only an undefined tool set or configuration short-circuits; an
	// empty tool set with a configured tool name is an unknown tool.
	if tools == nil || toolCallers == nil {
		return nil, nil
	}

	byName := make(map[string]types.Tool, len(tools))
	for _, t := range tools {
		byName[t.Name] = t
	}

	resolved := make(ResolvedToolCallers, len(toolCallers))
	for toolName, callers := range toolCallers {
		if _, ok := byName[toolName]; !ok {
			return nil, &providererrors.InvalidArgumentError{
				Field:   "experimental_toolCallers",
				Value:   toolCallers,
				Message: fmt.Sprintf("unknown tool \"%s\".", toolName),
			}
		}

		// TS `if (callers != null)`: an unset entry leaves the tool
		// unaffected (it is not hidden from the model).
		if callers == nil {
			continue
		}
		out := make([]string, len(callers))
		for i, caller := range callers {
			if caller == DirectToolCall {
				out[i] = caller
				continue
			}
			callerTool, ok := byName[caller]
			if !ok || callerTool.ExperimentalToolCaller == nil {
				return nil, &providererrors.InvalidArgumentError{
					Field:   "experimental_toolCallers",
					Message: fmt.Sprintf("tool \"%s\" contains an invalid caller.", toolName),
				}
			}
			out[i] = caller
			if callerTool.ExperimentalToolCaller.Type == types.ToolCallerTypeProvider {
				// the provider options of a provider-routed tool are read as a JSON
				// object below (PrepareToolsForToolCallers): one that is too large
				// or contains itself fails here, before any request, instead of
				// being read as no options
				if err := checkRoutedToolProviderOptions(toolName, byName[toolName].ProviderOptions); err != nil {
					return nil, err
				}
			}
		}
		resolved[toolName] = out
	}
	return resolved, nil
}

// PrepareToolsForToolCallers splits tools into the set used for execution
// (bound local callers, provider options merged onto routed tools) and the
// set exposed to the model (direct/provider-routed tools only; local
// caller-only callees are hidden), and collects the conversation messages
// that announce local caller catalogs. It mirrors the TypeScript SDK's
// prepareToolsForToolCallers.
//
// When toolCallers is nil, executionTools and modelTools are both tools
// unchanged and toolCallerMessages is nil.
func PrepareToolsForToolCallers(tools []types.Tool, toolCallers ResolvedToolCallers) (executionTools, modelTools []types.Tool, toolCallerMessages []types.Message) {
	if len(tools) == 0 || toolCallers == nil {
		return tools, tools, nil
	}

	order := make([]string, 0, len(tools))
	execByName := make(map[string]types.Tool, len(tools))
	for _, t := range tools {
		if _, exists := execByName[t.Name]; !exists {
			order = append(order, t.Name)
		}
		execByName[t.Name] = t
	}

	modelByName := make(map[string]types.Tool, len(execByName))
	inModel := make(map[string]bool, len(execByName))
	for name, t := range execByName {
		modelByName[name] = t
		inModel[name] = true
	}

	// Tools routed through each local caller, in tools' declaration order
	// (the order parameter tools itself arrived in). TypeScript threads
	// caller declaration order through Object.entries(toolCallers) --
	// ExperimentalToolCallers' own key order -- but that type is a Go map
	// here (map[string][]string) with no defined iteration order of its
	// own, so there is no equivalent order to recover once it arrives as a
	// Go value. The tools slice is Go's one ordered analogue of TypeScript's
	// insertion-ordered tools object (see ToolCallerDefinition.Bind's doc),
	// so a caller's routed tools are assembled in that order instead: the
	// deterministic, declaration-order-preserving choice available in Go,
	// and what callers that render an ordered catalog (e.g. pkg/codemode's
	// CodeModeTool) need to reproduce TypeScript's output for any single,
	// fixed set of tools.
	localToolsByCaller := make(map[string][]types.Tool)
	localToolIndexByCaller := make(map[string]map[string]int)

	for _, toolName := range order {
		callerNames, ok := toolCallers[toolName]
		if !ok {
			continue
		}
		tool := execByName[toolName]

		availableDirectly := false
		availableToProvider := false
		prepared := tool

		for _, callerName := range callerNames {
			if callerName == DirectToolCall {
				availableDirectly = true
				continue
			}
			callerTool, ok := execByName[callerName]
			if !ok || callerTool.ExperimentalToolCaller == nil {
				continue
			}
			caller := callerTool.ExperimentalToolCaller

			if caller.Type == types.ToolCallerTypeProvider {
				availableToProvider = true
				providerOpts := toolProviderOptionsObject(prepared.ProviderOptions)
				if caller.PrepareProviderOptions != nil {
					prepared.ProviderOptions = caller.PrepareProviderOptions(providerOpts)
				}
			} else {
				byName := localToolIndexByCaller[callerName]
				if byName == nil {
					byName = make(map[string]int)
					localToolIndexByCaller[callerName] = byName
				}
				if idx, exists := byName[toolName]; exists {
					localToolsByCaller[callerName][idx] = prepared
				} else {
					byName[toolName] = len(localToolsByCaller[callerName])
					localToolsByCaller[callerName] = append(localToolsByCaller[callerName], prepared)
				}
			}
		}

		execByName[toolName] = prepared

		if availableDirectly || availableToProvider {
			modelByName[toolName] = prepared
			inModel[toolName] = true
		} else {
			delete(modelByName, toolName)
			inModel[toolName] = false
		}
	}

	for _, callerName := range order {
		callerTool := execByName[callerName]
		caller := callerTool.ExperimentalToolCaller
		if caller == nil || caller.Type != types.ToolCallerTypeLocal || caller.Bind == nil {
			continue
		}

		callerTools := localToolsByCaller[callerName]
		bound := caller.Bind(callerTools)
		bound.Name = callerName
		execByName[callerName] = bound

		if inModel[callerName] {
			if caller.PrepareModelMessage == nil {
				modelByName[callerName] = bound
			} else if content := caller.PrepareModelMessage(callerTools); content != nil {
				toolCallerMessages = append(toolCallerMessages, types.Message{
					Role:    types.RoleUser,
					Content: []types.ContentPart{types.TextContent{Text: *content}},
				})
			}
		}
	}

	executionTools = make([]types.Tool, 0, len(order))
	modelTools = make([]types.Tool, 0, len(order))
	for _, name := range order {
		executionTools = append(executionTools, execByName[name])
		if inModel[name] {
			modelTools = append(modelTools, modelByName[name])
		}
	}

	return executionTools, modelTools, toolCallerMessages
}

// AppendToolCallerMessages appends toolCallerMessages to messages, skipping
// any whose single-text content already matches the most recent user
// message with plain text content, and skipping duplicates among the
// additions themselves. It mirrors the TypeScript SDK's
// appendToolCallerMessages. The returned slice is always a fresh copy; the
// input messages slice is never mutated.
func AppendToolCallerMessages(messages []types.Message, toolCallerMessages []types.Message) []types.Message {
	if len(toolCallerMessages) == 0 {
		return messages
	}

	existingUserText := make(map[string]bool)
	if latest := latestUserText(messages); latest != nil {
		existingUserText[*latest] = true
	}

	var additions []types.Message
	for _, msg := range toolCallerMessages {
		text, ok := singleTextContent(msg)
		if !ok || existingUserText[text] {
			continue
		}
		existingUserText[text] = true
		additions = append(additions, msg)
	}

	if len(additions) == 0 {
		return messages
	}

	out := make([]types.Message, len(messages), len(messages)+len(additions))
	copy(out, messages)
	return append(out, additions...)
}

// latestUserText returns the text of the last user message whose content is
// a single plain-text part, or nil if there is none.
func latestUserText(messages []types.Message) *string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != types.RoleUser {
			continue
		}
		if text, ok := singleTextContent(messages[i]); ok {
			return &text
		}
	}
	return nil
}

// singleTextContent returns the text of a message whose content is exactly
// one TextContent part.
func singleTextContent(msg types.Message) (string, bool) {
	if len(msg.Content) != 1 {
		return "", false
	}
	if tc, ok := msg.Content[0].(types.TextContent); ok {
		return tc.Text, true
	}
	return "", false
}

// maxOptionDerefs bounds the pointer / interface chain read below.
const maxOptionDerefs = 64

// checkRoutedToolProviderOptions fails a provider-routed tool whose provider
// options toolProviderOptionsObject could not read as a JSON object: options
// that contain themselves or are too large (CheckOptionCycle, its error text
// naming the tool), and options that cannot be encoded as JSON
// (providerutils.NormalizeOptionsJSONChecked), which would otherwise be read
// as no options.
func checkRoutedToolProviderOptions(toolName string, v interface{}) error {
	if err := providerutils.CheckOptionCycle("tools."+toolName, v); err != nil {
		return err
	}
	if v == nil {
		return nil
	}
	if _, isMap := v.(map[string]interface{}); isMap {
		return nil // read as is, never through its JSON form
	}
	// A func or chan as the whole value (a func or chan MEMBER is omitted
	// from the JSON form) cannot be read as options: an error, not "no
	// options" (the standing unencodable-options rule).
	for rv, derefs := reflect.ValueOf(v), 0; rv.IsValid() && derefs < maxOptionDerefs; derefs++ {
		switch rv.Kind() {
		case reflect.Func, reflect.Chan:
			return providererrors.NewArgumentError("providerOptions", fmt.Sprintf("providerOptions of tool %q cannot be encoded as JSON: a %s is not a JSON value", toolName, rv.Kind()), nil)
		case reflect.Pointer, reflect.Interface:
			if rv.IsNil() {
				rv = reflect.Value{}
				continue
			}
			rv = rv.Elem()
			continue
		}
		break
	}
	_, err := providerutils.NormalizeOptionsJSONChecked(map[string]interface{}{"tools." + toolName: v})
	return err
}

// toolProviderOptionsObject returns a tool's ProviderOptions as the JSON
// object TS hands to prepareProviderOptions: a map[string]interface{} as is,
// and a Go-typed value (map[string]map[string]interface{}, a typed options
// struct) through its JSON form (typed-option ruling, OVC-01). nil and
// non-object values give nil.
func toolProviderOptionsObject(v interface{}) map[string]interface{} {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]interface{}); ok {
		return m
	}
	m, _ := providerutils.NormalizeOptionsJSON(map[string]interface{}{"v": v})["v"].(map[string]interface{})
	return m
}

// checkPreparedTools validates tool names and applies the provider-options check of
// ResolveToolCallerConfiguration to the tools a PrepareStep result brings
// (PrepareToolsForToolCallers has no error return): options of a provider-routed
// tool that are too large or contain themselves fail the step before any request.
func checkPreparedTools(prepared PrepareStepOptions, callTools []types.Tool, resolved ResolvedToolCallers) error {
	if err := providerutils.ValidateUniqueToolNames(prepared.Tools); err != nil {
		return err
	}
	if prepared.Tools == nil || resolved == nil {
		return nil
	}
	byName := make(map[string]types.Tool, len(prepared.Tools)+len(callTools))
	for _, t := range callTools {
		byName[t.Name] = t
	}
	for _, t := range prepared.Tools {
		byName[t.Name] = t
	}
	for toolName, callers := range resolved {
		for _, caller := range callers {
			if ct, ok := byName[caller]; ok && ct.ExperimentalToolCaller != nil && ct.ExperimentalToolCaller.Type == types.ToolCallerTypeProvider {
				if err := checkRoutedToolProviderOptions(toolName, byName[toolName].ProviderOptions); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
