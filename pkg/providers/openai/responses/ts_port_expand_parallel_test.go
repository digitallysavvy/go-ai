package responses

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of expand-parallel-tool-call.test.ts. Go idiom: the TS promise that
// resolves to undefined is ExpandParallelToolCall returning ok == false; the
// providerMetadata of a TS tool-call is ToolCall.ProviderMetadata holding a
// ParallelToolCallMetadata (its input is empty on every child but the first,
// as TS omits it).

func tsportExpandTools() []types.Tool {
	return []types.Tool{
		{Type: types.ToolTypeFunction, Name: "weather", Parameters: map[string]interface{}{"type": "object"}},
		{Type: types.ToolTypeFunction, Name: "cityAttractions", Parameters: map[string]interface{}{"type": "object"}},
	}
}

func TestTSPortExpandParallelToolCall(t *testing.T) {
	// TS: packages/openai/src/responses/expand-parallel-tool-call.test.ts :: expandParallelToolCall > expands an internal parallel wrapper into declared tool calls
	t.Run("expands an internal parallel wrapper into declared tool calls", func(t *testing.T) {
		const wrapper = `{"tool_uses":[{"recipient_name":"functions.weather","parameters":{"location":"San Francisco"}},{"recipient_name":"functions.cityAttractions","parameters":{"city":"Rome"}}]}`
		got, ok := ExpandParallelToolCall("call_parallel", "parallel", wrapper, "fc_parallel", tsportExpandTools(), "openai")
		if !ok {
			t.Fatal("not expanded")
		}
		meta := func(input string, index int) map[string]interface{} {
			return map[string]interface{}{"openai": map[string]interface{}{"parallelToolCall": ParallelToolCallMetadata{
				ItemID: "fc_parallel", ToolCallID: "call_parallel", ToolName: "parallel", Input: input, Index: index, Count: 2}}}
		}
		want := []types.ToolCall{
			{ID: "call_parallel_0", ToolName: "weather", Arguments: map[string]interface{}{"location": "San Francisco"},
				RawArguments: `{"location":"San Francisco"}`, ProviderMetadata: meta(wrapper, 0)},
			{ID: "call_parallel_1", ToolName: "cityAttractions", Arguments: map[string]interface{}{"city": "Rome"},
				RawArguments: `{"city":"Rome"}`, ProviderMetadata: meta("", 1)},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %#v\nwant %#v", got, want)
		}
	})

	// TS: packages/openai/src/responses/expand-parallel-tool-call.test.ts :: expandParallelToolCall > does not expand a declared tool named parallel
	t.Run("does not expand a declared tool named parallel", func(t *testing.T) {
		tools := append(tsportExpandTools(), types.Tool{Type: types.ToolTypeFunction, Name: "parallel", Parameters: map[string]interface{}{"type": "object"}})
		input := `{"tool_uses":[{"recipient_name":"functions.weather","parameters":{"location":"Rome"}}]}`
		if got, ok := ExpandParallelToolCall("call_parallel", "parallel", input, "fc_parallel", tools, "openai"); ok || got != nil {
			t.Fatalf("expanded: %#v", got)
		}
	})

	// TS: packages/openai/src/responses/expand-parallel-tool-call.test.ts :: expandParallelToolCall > does not expand %s
	t.Run("does not expand %s", func(t *testing.T) {
		for _, c := range []struct{ name, input string }{
			{"invalid JSON", "not JSON"},
			{"an empty wrapper", `{"tool_uses":[]}`},
			{"an unavailable nested tool", `{"tool_uses":[{"recipient_name":"functions.unknown","parameters":{}}]}`},
			{"a recipient without the functions prefix", `{"tool_uses":[{"recipient_name":"weather","parameters":{}}]}`},
			{"non-object parameters", `{"tool_uses":[{"recipient_name":"functions.weather","parameters":null}]}`},
		} {
			if got, ok := ExpandParallelToolCall("call_parallel", "parallel", c.input, "fc_parallel", tsportExpandTools(), "openai"); ok || got != nil {
				t.Errorf("%s: expanded: %#v", c.name, got)
			}
		}
	})
}
