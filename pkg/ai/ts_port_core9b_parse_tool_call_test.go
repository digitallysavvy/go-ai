package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// parse-tool-call.test.ts, remaining cases (helpers from
// ts_port_core8_parse_tool_call_test.go). Unset TS fields are Go zero values.

func TestTSPortCore9b_ParseToolCall(t *testing.T) {
	sig := map[string]interface{}{"testProvider": map[string]interface{}{"signature": "sig"}}
	params := map[string]interface{}{"param1": "test", "param2": float64(42)}
	emptyTool := types.Tool{Name: "testTool", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}

	// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should successfully parse a valid provider-executed dynamic tool call
	t.Run("provider-executed dynamic", func(t *testing.T) {
		got := tsp8Parse(t, ParseToolCallOptions{
			ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: `{"param1": "test", "param2": 42}`, ProviderExecuted: true, Dynamic: true, ProviderMetadata: sig},
			Tools:    []types.Tool{},
		})
		if got.Invalid || got.Error != nil || !got.Dynamic || !got.ProviderExecuted || got.ID != "123" || got.ToolName != "testTool" ||
			!reflect.DeepEqual(got.Arguments, params) || !reflect.DeepEqual(got.ProviderMetadata, sig) {
			t.Fatalf("call = %+v", got)
		}
	})

	// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should successfully parse a valid tool call with provider metadata
	t.Run("provider metadata", func(t *testing.T) {
		got := tsp8Parse(t, ParseToolCallOptions{
			ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: `{"param1": "test", "param2": 42}`, ProviderMetadata: sig},
			Tools:    []types.Tool{tsp8TwoParamTool()},
		})
		if got.Invalid || got.Error != nil || got.Dynamic || got.ProviderExecuted || got.Title != "" || got.ID != "123" || got.ToolName != "testTool" ||
			!reflect.DeepEqual(got.Arguments, params) || !reflect.DeepEqual(got.ProviderMetadata, sig) {
			t.Fatalf("call = %+v", got)
		}
	})

	// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should successfully process empty object tool calls for tools that have no inputSchema
	t.Run("empty object input", func(t *testing.T) {
		got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: "{}"}, Tools: []types.Tool{emptyTool}})
		if got.Invalid || got.Error != nil || got.Dynamic || got.ProviderExecuted || got.ProviderMetadata != nil || got.Title != "" ||
			got.ID != "123" || got.ToolName != "testTool" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{}) {
			t.Fatalf("call = %+v", got)
		}
	})

	// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should throw NoSuchToolError when tools is null
	t.Run("no tools", func(t *testing.T) {
		got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: "{}"}, Tools: nil})
		if !got.Invalid || !got.Dynamic || !IsNoSuchToolError(got.Error) || got.Error.Error() != "Model tried to call unavailable tool 'testTool'. No tools are available." ||
			got.ID != "123" || got.ToolName != "testTool" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{}) || got.ProviderExecuted || got.ProviderMetadata != nil || got.Title != "" {
			t.Fatalf("call = %+v (error %v)", got, got.Error)
		}
	})

	// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should throw NoSuchToolError when tool is not found
	t.Run("tool not found", func(t *testing.T) {
		got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "123", ToolName: "nonExistentTool", RawArguments: "{}"}, Tools: []types.Tool{tsp8TwoParamTool()}})
		if !got.Invalid || !got.Dynamic || !IsNoSuchToolError(got.Error) || got.Error.Error() != "Model tried to call unavailable tool 'nonExistentTool'. Available tools: testTool." ||
			got.ID != "123" || got.ToolName != "nonExistentTool" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{}) || got.ProviderExecuted || got.ProviderMetadata != nil || got.Title != "" {
			t.Fatalf("call = %+v (error %v)", got, got.Error)
		}
	})
}
