package providerutils

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS toResponseMessages (to-response-messages.ts) is Go ConvertToResponseMessages.
// Go idiom: the TS inline snapshot is compared as the decoded JSON of the
// returned []types.Message (TS `undefined` fields are absent); a TS zod schema
// or toModelOutput is not part of this unit in Go (parsed input and model output
// arrive already computed), which is stated per case.

func tsPortMessagesJSON(t *testing.T, messages []types.Message) []any {
	t.Helper()
	raw, err := json.Marshal(messages)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got []any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return got
}

// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > provider-executed tool calls > should include provider-executed tool calls and results
func TestTSPortToResponseMessagesProviderExecutedToolCallsAndResults(t *testing.T) {
	input := map[string]interface{}{"query": "San Francisco major news events June 22 2025"}
	messages := ConvertToResponseMessages(nil, []types.ContentPart{
		types.TextContent{Text: "Let me search for recent news from San Francisco."},
		types.ToolCallContent{
			ToolCallID: "srvtoolu_011cNtbtzFARKPcAcp7w4nh9", ToolName: "web_search",
			Arguments: input, ProviderExecuted: true,
		},
		types.ToolResultContent{
			ToolCallID: "srvtoolu_011cNtbtzFARKPcAcp7w4nh9", ToolName: "web_search", Input: input,
			Result:           []interface{}{map[string]interface{}{"url": "https://patch.com/california/san-francisco/calendar"}},
			ProviderExecuted: true,
		},
		types.TextContent{Text: "Based on the search results, several significant events took place in San Francisco yesterday (June 22, 2025). Here are the main highlights:\n\n1. Juneteenth Celebration:\n"},
	}, nil)
	want := []any{map[string]any{
		"role": "assistant",
		"content": []any{
			map[string]any{"type": "text", "text": "Let me search for recent news from San Francisco."},
			map[string]any{"type": "tool-call", "toolCallId": "srvtoolu_011cNtbtzFARKPcAcp7w4nh9", "toolName": "web_search",
				"input": map[string]any{"query": "San Francisco major news events June 22 2025"}, "providerExecuted": true},
			map[string]any{"type": "tool-result", "toolCallId": "srvtoolu_011cNtbtzFARKPcAcp7w4nh9", "toolName": "web_search",
				"output": map[string]any{"type": "json", "value": []any{map[string]any{"url": "https://patch.com/california/san-francisco/calendar"}}}},
			map[string]any{"type": "text", "text": "Based on the search results, several significant events took place in San Francisco yesterday (June 22, 2025). Here are the main highlights:\n\n1. Juneteenth Celebration:\n"},
		},
	}}
	if got := tsPortMessagesJSON(t, messages); !reflect.DeepEqual(got, want) {
		t.Fatalf("messages = %#v\nwant %#v", got, want)
	}
}

// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > tool approval request > should preserve schema input when the approved input was transformed
func TestTSPortToResponseMessagesPreservesSchemaInputWhenApprovedInputWasTransformed(t *testing.T) {
	// Not asserted: parseToolCall running the zod transform (z.string().transform(Number));
	// the parsed call {count: 3} and the pre-parse input {count: "3"} are given.
	call := types.ToolCall{ID: "count-call", ToolName: "count", Arguments: map[string]interface{}{"count": float64(3)}}
	messages := ConvertToResponseMessages(nil, []types.ContentPart{
		types.ToolCallContent{ToolCallID: "count-call", ToolName: "count", Arguments: call.Arguments},
		types.ToolApprovalRequestContent{
			ApprovalID: "approval-1", ToolCallID: "count-call", ToolCall: call,
			InputSchemaInput: map[string]interface{}{"count": "3"},
		},
	}, nil)
	got := tsPortMessagesJSON(t, messages)
	if len(got) != 1 {
		t.Fatalf("messages = %#v, want one assistant message", got)
	}
	msg, _ := got[0].(map[string]any)
	content, _ := msg["content"].([]any)
	if msg["role"] != "assistant" || len(content) != 2 {
		t.Fatalf("message = %#v, want an assistant message with 2 parts", msg)
	}
	callPart, _ := content[0].(map[string]any)
	reqPart, _ := content[1].(map[string]any)
	if callPart["type"] != "tool-call" || !reflect.DeepEqual(callPart["input"], map[string]any{"count": float64(3)}) {
		t.Errorf("tool-call part = %#v, want input {count: 3}", callPart)
	}
	if reqPart["type"] != "tool-approval-request" || !reflect.DeepEqual(reqPart["inputSchemaInput"], map[string]any{"count": "3"}) {
		t.Errorf("approval request part = %#v, want inputSchemaInput {count: \"3\"}", reqPart)
	}
}

// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should sanitize invalid tool call with non-object input to empty object
func TestTSPortToResponseMessagesSanitizesInvalidToolCallWithNonObjectInputToEmptyObject(t *testing.T) {
	// Not asserted: the tool-error part's own `input` string (ToolErrorContent.Input is a
	// decoded map in Go; the model-facing tool message does not carry it).
	messages := ConvertToResponseMessages(nil, []types.ContentPart{
		types.ToolCallContent{
			ToolCallID: "call-1", ToolName: "weather", Input: "{ city: San Francisco, }",
			Dynamic: true, Invalid: true, Error: "JSON parsing failed",
		},
		types.ToolErrorContent{
			ToolCallID: "call-1", ToolName: "weather",
			Error: "Invalid input for tool weather: JSON parsing failed", Dynamic: true,
		},
	}, nil)
	want := []any{
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool-call", "toolCallId": "call-1", "toolName": "weather", "input": map[string]any{}},
		}},
		map[string]any{"role": "tool", "content": []any{
			map[string]any{"type": "tool-result", "toolCallId": "call-1", "toolName": "weather",
				"output": map[string]any{"type": "error-text", "value": "Invalid input for tool weather: JSON parsing failed"}},
		}},
	}
	if got := tsPortMessagesJSON(t, messages); !reflect.DeepEqual(got, want) {
		t.Fatalf("messages = %#v\nwant %#v", got, want)
	}
}
