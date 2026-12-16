//go:build tsportred

package openai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Finding, not credited: TS replaces a real cycle in tool-call input with the
// string "[Circular]" (convert-to-openai-chat-messages.test.ts "preserves
// shared tool argument objects while replacing real cycles"; the BigInt rows
// share the cycle handling). Go fails the request with "cannot be encoded as
// JSON ... encountered a cycle". Run with -tags tsportred.
func TestTSPortRedChatMessagesSharedArgumentsAndCycles(t *testing.T) {
	shared := map[string]interface{}{"value": float64(42)}
	input := map[string]interface{}{"a": shared, "b": shared}
	input["self"] = input
	msgs := tsChatMessages(t, types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_shared", ToolName: "inspect", Arguments: input}}})
	calls, _ := msgs[0]["tool_calls"].([]map[string]interface{})
	if len(calls) != 1 {
		t.Fatalf("messages = %#v", msgs)
	}
	fn, _ := calls[0]["function"].(map[string]interface{})
	if want := `{"a":{"value":42},"b":{"value":42},"self":"[Circular]"}`; fn["arguments"] != want {
		t.Fatalf("arguments = %v, want %s", fn["arguments"], want)
	}
}
