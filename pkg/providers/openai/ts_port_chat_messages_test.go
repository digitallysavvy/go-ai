package openai

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Port of cases of packages/openai/src/chat/convert-to-openai-chat-messages.test.ts
// through the chat request body.

func tsChatMessages(t *testing.T, messages ...types.Message) []map[string]interface{} {
	t.Helper()
	m := NewLanguageModel(New(Config{APIKey: "test-api-key"}), "gpt-4o")
	done := make(chan struct{})
	var body map[string]interface{}
	var err error
	go func() {
		defer close(done)
		body, _, err = m.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Messages: messages}}, false)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("conversion did not finish")
	}
	if err != nil {
		t.Fatal(err)
	}
	return body["messages"].([]map[string]interface{})
}

// TS: packages/openai/src/chat/convert-to-openai-chat-messages.test.ts :: tool calls > should wrap tool errors $output
func TestTSPortChatMessagesWrapsToolErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		output   types.ToolResultOutput
		expected string
	}{
		{"error-text", types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "E42"}, `{"error":"E42"}`},
		{"error-json", types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]interface{}{"code": "E42"}}, `{"error":{"code":"E42"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := tc.output
			msgs := tsChatMessages(t, types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "error-tool", ToolName: "deploy", Output: &out}}})
			if len(msgs) != 1 || msgs[0]["role"] != "tool" || msgs[0]["tool_call_id"] != "error-tool" || msgs[0]["content"] != tc.expected {
				t.Fatalf("messages = %#v", msgs)
			}
		})
	}
}

// Shared-but-not-cyclic half of the TS "preserves shared tool argument objects
// while replacing real cycles" case (the cycle half is the tsportred finding in
// ts_port_chat_messages_red_test.go): the same object referenced twice encodes
// normally. Not a directive: the TS case is not credited until the cycle half
// passes.
func TestChatMessagesSharedToolArgumentsWithoutCycle(t *testing.T) {
	shared := map[string]interface{}{"value": float64(42)}
	input := map[string]interface{}{"a": shared, "b": shared}
	msgs := tsChatMessages(t, types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_shared", ToolName: "inspect", Arguments: input}}})
	calls, _ := msgs[0]["tool_calls"].([]map[string]interface{})
	if len(calls) != 1 {
		t.Fatalf("messages = %#v", msgs)
	}
	fn, _ := calls[0]["function"].(map[string]interface{})
	if want := `{"a":{"value":42},"b":{"value":42}}`; fn["arguments"] != want {
		t.Fatalf("arguments = %v, want %s", fn["arguments"], want)
	}
}
