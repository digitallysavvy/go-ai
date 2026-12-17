package openai

import (
	"math/big"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tsChatToolArgs(t *testing.T, input map[string]interface{}, id, name string) string {
	t.Helper()
	msgs := tsChatMessages(t, types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: id, ToolName: name, Arguments: input}}})
	calls, _ := msgs[0]["tool_calls"].([]map[string]interface{})
	if len(msgs) != 1 || len(calls) != 1 || calls[0]["id"] != id || calls[0]["type"] != "function" {
		t.Fatalf("messages = %#v", msgs)
	}
	fn, _ := calls[0]["function"].(map[string]interface{})
	if fn["name"] != name {
		t.Fatalf("function = %#v", fn)
	}
	s, _ := fn["arguments"].(string)
	return s
}

// TS: packages/openai/src/chat/convert-to-openai-chat-messages.test.ts :: tool calls > should serialize BigInt and circular structures in tool arguments without crashing
func TestTSPortChatMessagesBigIntAndCircularToolArguments(t *testing.T) {
	count, _ := new(big.Int).SetString("9007199254740993", 10)
	circular := map[string]interface{}{"count": count}
	circular["self"] = circular
	if got, want := tsChatToolArgs(t, circular, "call-2", "computeStats"), `{"count":"9007199254740993","self":"[Circular]"}`; got != want {
		t.Fatalf("arguments = %s, want %s", got, want)
	}
}

// TS: packages/openai/src/chat/convert-to-openai-chat-messages.test.ts :: preserves shared tool argument objects while replacing real cycles
func TestTSPortChatMessagesSharedArgumentsAndCycles(t *testing.T) {
	shared := map[string]interface{}{"value": float64(42)}
	input := map[string]interface{}{"a": shared, "b": shared}
	input["self"] = input
	if got, want := tsChatToolArgs(t, input, "call_shared", "inspect"), `{"a":{"value":42},"b":{"value":42},"self":"[Circular]"}`; got != want {
		t.Fatalf("arguments = %s, want %s", got, want)
	}
}

// TS: packages/openai/src/chat/convert-to-openai-chat-messages.test.ts :: serializes tool results with BigInt and real cycles
func TestTSPortChatMessagesToolResultBigIntAndCycles(t *testing.T) {
	value := map[string]interface{}{"count": big.NewInt(42)}
	value["self"] = value
	msgs := tsChatMessages(t, types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call1", ToolName: "inspect", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: value}}}})
	if len(msgs) != 1 || msgs[0]["content"] != `{"count":"42","self":"[Circular]"}` {
		t.Fatalf("messages = %#v", msgs)
	}
}
