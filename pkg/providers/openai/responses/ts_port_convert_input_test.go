package responses

import (
	"encoding/json"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of cases of packages/openai/src/responses/convert-to-openai-responses-input.test.ts
// (second batch). Helpers tsportATExpectInput / tsportATNorm are in
// ts_port_additional_tools_test.go.

func tsportCIText(s string) types.TextContent { return types.TextContent{Text: s} }

func tsportCIOpenAI(kv map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"openai": kv}
}

func tsportCIConvert(t *testing.T, messages []types.Message, store bool) ([]interface{}, []types.Warning) {
	t.Helper()
	got, warnings, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: messages}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: store})
	if err != nil {
		t.Fatal(err)
	}
	return got, warnings
}

func tsportCIUser(s string) map[string]interface{} {
	return map[string]interface{}{"role": "user", "content": []interface{}{map[string]interface{}{"type": "input_text", "text": s}}}
}

func TestTSPortConvertInputTextOnlyMessages(t *testing.T) {
	// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > user messages > should convert messages with only a text part to a string content
	t.Run("user", func(t *testing.T) {
		got, _ := tsportCIConvert(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{tsportCIText("Hello")}}}, true)
		tsportATExpectInput(t, got, tsportCIUser("Hello"))
	})
	// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > assistant messages > should convert messages with only a text part to a string content
	t.Run("assistant", func(t *testing.T) {
		got, _ := tsportCIConvert(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{tsportCIText("Hello")}}}, true)
		tsportATExpectInput(t, got, map[string]interface{}{"role": "assistant", "content": "Hello"})
	})
}

func tsportCIReasoningAcrossMessages(store, withEncrypted bool) []types.Message {
	r := func(text, id, enc string) types.ReasoningContent {
		o := map[string]interface{}{"itemId": id}
		if enc != "" {
			o["reasoningEncryptedContent"] = enc
		}
		return types.ReasoningContent{Text: text, ProviderOptions: tsportCIOpenAI(o)}
	}
	enc := func(s string) string {
		if withEncrypted {
			return s
		}
		return ""
	}
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{tsportCIText("First user question")}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			r("First reasoning step (message 1)", "reasoning_001", ""),
			r("Second reasoning step (message 1)", "reasoning_001", enc("encrypted_content_001")),
			tsportCIText("First response"),
		}},
		{Role: types.RoleUser, Content: []types.ContentPart{tsportCIText("Second user question")}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			r("First reasoning step (message 2)", "reasoning_002", enc("encrypted_content_002")),
			tsportCIText("Second response"),
		}},
	}
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > assistant messages > reasoning messages (store: false) > merging and sequencing > should handle reasoning across multiple assistant messages
func TestTSPortConvertInputReasoningAcrossMessagesStored(t *testing.T) {
	got, warnings := tsportCIConvert(t, tsportCIReasoningAcrossMessages(true, false), true)
	tsportATExpectInput(t, got,
		tsportCIUser("First user question"),
		map[string]interface{}{"id": "reasoning_001", "type": "item_reference"},
		map[string]interface{}{"role": "assistant", "content": "First response"},
		tsportCIUser("Second user question"),
		map[string]interface{}{"id": "reasoning_002", "type": "item_reference"},
		map[string]interface{}{"role": "assistant", "content": "Second response"},
	)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > assistant messages > reasoning messages (store: false) > merging and sequencing > should handle reasoning across multiple assistant messages #2
func TestTSPortConvertInputReasoningAcrossMessagesEncrypted(t *testing.T) {
	got, warnings := tsportCIConvert(t, tsportCIReasoningAcrossMessages(false, true), false)
	summary := func(texts ...string) []interface{} {
		out := []interface{}{}
		for _, s := range texts {
			out = append(out, map[string]interface{}{"type": "summary_text", "text": s})
		}
		return out
	}
	tsportATExpectInput(t, got,
		tsportCIUser("First user question"),
		map[string]interface{}{"encrypted_content": "encrypted_content_001", "id": "reasoning_001", "type": "reasoning",
			"summary": summary("First reasoning step (message 1)", "Second reasoning step (message 1)")},
		map[string]interface{}{"role": "assistant", "content": "First response"},
		tsportCIUser("Second user question"),
		map[string]interface{}{"encrypted_content": "encrypted_content_002", "id": "reasoning_002", "type": "reasoning",
			"summary": summary("First reasoning step (message 2)")},
		map[string]interface{}{"role": "assistant", "content": "Second response"},
	)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
}

func tsportCIBreakpoint() map[string]interface{} { return map[string]interface{}{"mode": "explicit"} }

func tsportCITool(callID, toolName string, output types.ToolResultOutput, opts map[string]interface{}) types.ToolResultContent {
	return types.ToolResultContent{ToolCallID: callID, ToolName: toolName, Output: &output, ProviderOptions: opts}
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > tool messages > custom tool: %s > should wrap tool errors $output
func TestTSPortConvertInputWrapsToolErrors(t *testing.T) {
	for _, isCustom := range []bool{false, true} {
		for _, tc := range []struct {
			name     string
			output   types.ToolResultOutput
			expected string
		}{
			{"error-text", types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "E42"}, `{"error":"E42"}`},
			{"error-json", types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]interface{}{"code": "E42"}}, `{"error":{"code":"E42"}}`},
		} {
			for _, hasOutputSchema := range []bool{false, true} {
				for _, hasBreakpoint := range []bool{false, true} {
					name := tc.name
					if isCustom {
						name += "/custom"
					}
					if hasOutputSchema {
						name += "/outputSchema"
					}
					if hasBreakpoint {
						name += "/breakpoint"
					}
					t.Run(name, func(t *testing.T) {
						var po map[string]interface{}
						if hasBreakpoint {
							po = tsportCIOpenAI(map[string]interface{}{"promptCacheBreakpoint": tsportCIBreakpoint()})
						}
						opts := ConvertOptions{ProviderOptionsName: "openai", Store: true, IncludePromptCacheBreakpoint: true}
						if isCustom {
							opts.CustomToolNames = map[string]bool{"deploy": true}
						}
						if hasOutputSchema {
							opts.OutputSchemaToolNames = map[string]bool{"deploy": true}
						}
						got, warnings, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{tsportCITool("call_error", "deploy", tc.output, po)}}}}, "system", opts)
						if err != nil {
							t.Fatal(err)
						}
						typ := "function_call_output"
						if isCustom {
							typ = "custom_tool_call_output"
						}
						var out interface{} = tc.expected
						if hasBreakpoint {
							out = []interface{}{map[string]interface{}{"type": "input_text", "text": tc.expected, "prompt_cache_breakpoint": tsportCIBreakpoint()}}
						}
						tsportATExpectInput(t, got, map[string]interface{}{"type": typ, "call_id": "call_error", "output": out})
						if len(warnings) != 0 {
							t.Fatalf("warnings = %v", warnings)
						}
					})
				}
			}
		}
	}
}

func tsportCIScalarOutputs() []struct {
	output       types.ToolResultOutput
	expectedText string
} {
	return []struct {
		output       types.ToolResultOutput
		expectedText string
	}{
		{types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "stable tool output"}, "stable tool output"},
		{types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"stable": true}}, `{"stable":true}`},
		{types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "tool error"}, `{"error":"tool error"}`},
		{types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]interface{}{"error": "boom"}}, `{"error":{"error":"boom"}}`},
		{types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "execution denied", ReasonSet: true}, "execution denied"},
	}
}

func tsportCIScalarBreakpoints(t *testing.T, idPrefix, toolName string, opts ConvertOptions) {
	t.Helper()
	providerOptions := tsportCIOpenAI(map[string]interface{}{"promptCacheBreakpoint": tsportCIBreakpoint()})
	var parts []types.ContentPart
	var want []interface{}
	for i, so := range tsportCIScalarOutputs() {
		for _, placement := range []string{"output", "tool-result"} {
			out := so.output
			var partOpts map[string]interface{}
			if placement == "output" {
				out.ProviderOptions = providerOptions
			} else {
				partOpts = providerOptions
			}
			id := idPrefix + string(rune('0'+i)) + "_" + placement
			parts = append(parts, tsportCITool(id, toolName, out, partOpts))
			typ := "function_call_output"
			if opts.CustomToolNames[toolName] {
				typ = "custom_tool_call_output"
			}
			want = append(want, map[string]interface{}{"type": typ, "call_id": id, "output": []interface{}{
				map[string]interface{}{"type": "input_text", "text": so.expectedText, "prompt_cache_breakpoint": tsportCIBreakpoint()}}})
		}
	}
	opts.ProviderOptionsName, opts.Store, opts.IncludePromptCacheBreakpoint = "openai", true, true
	got, warnings, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{{Role: types.RoleTool, Content: parts}}}, "system", opts)
	if err != nil {
		t.Fatal(err)
	}
	tsportATExpectInput(t, got, want...)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > tool messages > should preserve prompt cache breakpoints on scalar tool results
func TestTSPortConvertInputScalarToolResultBreakpoints(t *testing.T) {
	tsportCIScalarBreakpoints(t, "call_", "lookup", ConvertOptions{})
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > custom tool calls > should preserve prompt cache breakpoints on scalar custom tool results
func TestTSPortConvertInputScalarCustomToolResultBreakpoints(t *testing.T) {
	tsportCIScalarBreakpoints(t, "call_custom_", "write_sql", ConvertOptions{CustomToolNames: map[string]bool{"write_sql": true}})
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > tool messages > should convert single tool result part with json value
func TestTSPortConvertInputSingleJSONToolResult(t *testing.T) {
	got, _ := tsportCIConvert(t, []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{tsportCITool("call_123", "search",
		types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: json.RawMessage(`{"temperature":"72°F","condition":"Sunny"}`)}, nil)}}}, true)
	tsportATExpectInput(t, got, map[string]interface{}{"call_id": "call_123", "output": `{"temperature":"72°F","condition":"Sunny"}`, "type": "function_call_output"})
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > tool messages > should convert multiple tool result parts in a single message
func TestTSPortConvertInputMultipleToolResults(t *testing.T) {
	got, _ := tsportCIConvert(t, []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
		tsportCITool("call_123", "search", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: json.RawMessage(`{"temperature":"72°F","condition":"Sunny"}`)}, nil),
		tsportCITool("call_456", "calculator", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: float64(4)}, nil),
	}}}, true)
	tsportATExpectInput(t, got,
		map[string]interface{}{"type": "function_call_output", "call_id": "call_123", "output": `{"temperature":"72°F","condition":"Sunny"}`},
		map[string]interface{}{"type": "function_call_output", "call_id": "call_456", "output": "4"})
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > tool messages > should reject execution-denied programmatic tool results
func TestTSPortConvertInputRejectsDeniedProgrammaticResults(t *testing.T) {
	_, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{
			ToolCallID: "call_denied_123", ToolName: "search", Arguments: map[string]interface{}{"query": "test"},
			ProviderOptions: tsportCIOpenAI(map[string]interface{}{"caller": map[string]interface{}{"type": "program", "callerId": "program_call_123"}}),
		}}},
		{Role: types.RoleTool, Content: []types.ContentPart{tsportCITool("call_denied_123", "search",
			types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "User denied the tool execution", ReasonSet: true}, nil)}},
	}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: true})
	if !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("err = %v, want UnsupportedFunctionalityError", err)
	}
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > provider-defined tools > provider-executed shell > should reconstruct the shell call and output with store: false
func TestTSPortConvertInputShellCallAndOutputStoreFalse(t *testing.T) {
	got, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{tsportCIText("Run `printf hello` using the shell tool.")}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call_shell", ToolName: "shell", ProviderExecuted: true,
				Arguments:       map[string]interface{}{"action": map[string]interface{}{"commands": []interface{}{"printf hello"}}},
				ProviderOptions: tsportCIOpenAI(map[string]interface{}{"itemId": "shell_item"})},
			tsportCITool("call_shell", "shell", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"output": []interface{}{
				map[string]interface{}{"stdout": "hello", "stderr": "", "outcome": map[string]interface{}{"type": "exit", "exitCode": float64(0)}}}}}, nil),
			tsportCIText("hello"),
		}},
		{Role: types.RoleUser, Content: []types.ContentPart{tsportCIText("What did the command print?")}},
	}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: false, HasShellTool: true, ProviderToolNames: hostedNames})
	if err != nil {
		t.Fatal(err)
	}
	norm, _ := tsportATNorm(t, got).([]interface{})
	contains := func(want interface{}) {
		t.Helper()
		w := tsportATNorm(t, want)
		for _, item := range norm {
			if reflect.DeepEqual(item, w) {
				return
			}
		}
		t.Fatalf("input does not contain %v\n%v", w, norm)
	}
	contains(map[string]interface{}{"type": "shell_call", "call_id": "call_shell", "id": "shell_item", "status": "completed",
		"action": map[string]interface{}{"commands": []interface{}{"printf hello"}}})
	contains(map[string]interface{}{"type": "shell_call_output", "call_id": "call_shell", "output": []interface{}{
		map[string]interface{}{"stdout": "hello", "stderr": "", "outcome": map[string]interface{}{"type": "exit", "exit_code": float64(0)}}}})
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: convertToOpenAIResponsesInput > programmatic tool calling > should replay program items and preserve nested function caller linkage
func TestTSPortConvertInputProgramItemsAndCallerLinkage(t *testing.T) {
	caller := map[string]interface{}{"type": "program", "callerId": "program_call_1"}
	got, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "program_call_1", ToolName: "program", ProviderExecuted: true,
				Arguments:       map[string]interface{}{"code": `const value = await tools.get_inventory({ sku: "A" });`, "fingerprint": "fingerprint_1"},
				ProviderOptions: tsportCIOpenAI(map[string]interface{}{"itemId": "program_item_1"})},
			types.ToolCallContent{ToolCallID: "function_call_1", ToolName: "get_inventory", Arguments: map[string]interface{}{"sku": "A"},
				ProviderOptions: tsportCIOpenAI(map[string]interface{}{"itemId": "function_item_1", "caller": caller})},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{tsportCITool("function_call_1", "get_inventory",
			types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: json.RawMessage(`{"sku":"A","availableUnits":42}`)},
			tsportCIOpenAI(map[string]interface{}{"caller": caller}))}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{tsportCITool("program_call_1", "program",
			types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"result": `{"availableUnits":42}`, "status": "completed"}},
			tsportCIOpenAI(map[string]interface{}{"itemId": "program_output_item_1"}))}},
	}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: false, ProviderToolNames: map[string]string{"program": "programmatic_tool_calling"}})
	if err != nil {
		t.Fatal(err)
	}
	callerOut := map[string]interface{}{"type": "program", "caller_id": "program_call_1"}
	tsportATExpectInput(t, got,
		map[string]interface{}{"type": "program", "id": "program_item_1", "call_id": "program_call_1", "code": `const value = await tools.get_inventory({ sku: "A" });`, "fingerprint": "fingerprint_1"},
		map[string]interface{}{"type": "function_call", "call_id": "function_call_1", "name": "get_inventory", "arguments": `{"sku":"A"}`, "caller": callerOut},
		map[string]interface{}{"type": "function_call_output", "call_id": "function_call_1", "output": `{"sku":"A","availableUnits":42}`, "caller": callerOut},
		map[string]interface{}{"type": "program_output", "id": "program_output_item_1", "call_id": "program_call_1", "result": `{"availableUnits":42}`, "status": "completed"},
	)
}

// TS: packages/openai/src/responses/convert-to-openai-responses-input-tool-search.test.ts :: preserves distinct hosted tool search item references from provider metadata
func TestTSPortConvertInputHostedToolSearchItemReferences(t *testing.T) {
	out := types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"tools": []interface{}{map[string]interface{}{"name": "get_weather", "type": "function"}}}}
	got, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ToolCallContent{ToolCallID: "tsc_hosted_123", ToolName: "tool_search", ProviderExecuted: true,
			Arguments:        map[string]interface{}{"arguments": map[string]interface{}{"paths": []interface{}{"get_weather"}}, "call_id": nil},
			ProviderMetadata: json.RawMessage(`{"openai":{"itemId":"tsc_hosted_123"}}`)},
		types.ToolResultContent{ToolCallID: "tsc_hosted_123", ToolName: "tool_search", Output: &out,
			ProviderMetadata: json.RawMessage(`{"openai":{"itemId":"tso_hosted_456"}}`)},
	}}}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: true, ToolSearchToolName: "tool_search"})
	if err != nil {
		t.Fatal(err)
	}
	tsportATExpectInput(t, got,
		map[string]interface{}{"type": "item_reference", "id": "tsc_hosted_123"},
		map[string]interface{}{"type": "item_reference", "id": "tso_hosted_456"})
}

// Shared-but-not-cyclic half of the TS case "preserves shared tool argument
// objects while replacing real cycles" (cycle half: tsportred finding). The
// row is withheld: its red test carries no directive.
func TestTSPortConvertInputSharedArgumentsWithoutCycle(t *testing.T) {
	shared := map[string]interface{}{"value": float64(42)}
	got, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ToolCallContent{ToolCallID: "call_shared", ToolName: "inspect", Arguments: map[string]interface{}{"a": shared, "b": shared}}}}}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: false})
	if err != nil {
		t.Fatal(err)
	}
	tsportATExpectInput(t, got, map[string]interface{}{"type": "function_call", "call_id": "call_shared", "name": "inspect", "arguments": `{"a":{"value":42},"b":{"value":42}}`})
}

// TS: packages/openai/src/responses/openai-responses-computer.test.ts :: OpenAI Responses computer tool > serializes screenshot output (store: $store, previous response: $hasPreviousResponseId)
func TestTSPortConvertInputComputerScreenshotOutput(t *testing.T) {
	for _, tc := range []struct {
		name               string
		store, hasPrevious bool
		expectedCall       map[string]interface{}
	}{
		{"store true", true, false, map[string]interface{}{"type": "item_reference", "id": "computer_item_123"}},
		{"store false", false, false, map[string]interface{}{
			"type": "computer_call", "id": "computer_item_123", "call_id": "computer_call_123", "status": "completed",
			"actions":               []interface{}{map[string]interface{}{"type": "scroll", "x": float64(10), "y": float64(20), "scroll_x": float64(0), "scroll_y": float64(100)}},
			"pending_safety_checks": []interface{}{map[string]interface{}{"id": "safety_123", "code": "confirm_action"}},
		}},
		{"store true, previous response", true, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{
				{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "computer_call_123", ToolName: "computer",
					Arguments: map[string]interface{}{
						"actions":             []interface{}{map[string]interface{}{"type": "scroll", "x": float64(10), "y": float64(20), "scrollX": float64(0), "scrollY": float64(100)}},
						"pendingSafetyChecks": []interface{}{map[string]interface{}{"id": "safety_123", "code": "confirm_action"}},
						"status":              "completed",
					},
					ProviderOptions: tsportCIOpenAI(map[string]interface{}{"itemId": "computer_item_123"})}}},
				{Role: types.RoleTool, Content: []types.ContentPart{tsportCITool("computer_call_123", "computer", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{
					"output":                   map[string]interface{}{"type": "computer_screenshot", "imageUrl": "data:image/png;base64,c2NyZWVuc2hvdA==", "detail": "original"},
					"acknowledgedSafetyChecks": []interface{}{map[string]interface{}{"id": "safety_123", "code": "confirm_action"}},
				}}, nil)}},
			}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: tc.store, HasPreviousResponseID: tc.hasPrevious, HasComputerTool: true, ProviderToolNames: map[string]string{"computer": "computer"}})
			if err != nil {
				t.Fatal(err)
			}
			var want []interface{}
			if tc.expectedCall != nil {
				want = append(want, tc.expectedCall)
			}
			want = append(want, map[string]interface{}{
				"type": "computer_call_output", "call_id": "computer_call_123",
				"output":                     map[string]interface{}{"type": "computer_screenshot", "image_url": "data:image/png;base64,c2NyZWVuc2hvdA==", "detail": "original"},
				"acknowledged_safety_checks": []interface{}{map[string]interface{}{"id": "safety_123", "code": "confirm_action"}},
			})
			tsportATExpectInput(t, got, want...)
		})
	}
}

// TS: packages/openai/src/responses/openai-responses-computer.test.ts :: OpenAI Responses computer tool > serializes file ID screenshot output
func TestTSPortConvertInputComputerFileIDScreenshotOutput(t *testing.T) {
	got, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{
		{Role: types.RoleTool, Content: []types.ContentPart{tsportCITool("computer_call_123", "computer", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{
			"output": map[string]interface{}{"type": "computer_screenshot", "fileId": "file_screenshot_123"},
		}}, nil)}},
	}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: true, HasComputerTool: true, ProviderToolNames: map[string]string{"computer": "computer"}})
	if err != nil {
		t.Fatal(err)
	}
	tsportATExpectInput(t, got, map[string]interface{}{
		"type": "computer_call_output", "call_id": "computer_call_123",
		"output": map[string]interface{}{"type": "computer_screenshot", "file_id": "file_screenshot_123"},
	})
}
