package types

import (
	"encoding/json"
	"reflect"
	"testing"
)

// r111rtfix CR-5: the approval response writes toolCall as ToolCallContent
// (toolCallId, input); the decoder must read that shape back.
func TestR111rtfixToolApprovalResponseKeepsToolCall(t *testing.T) {
	in := `{"type":"tool-approval-response","approvalId":"a","toolCall":{"type":"tool-call","toolCallId":"tc1","toolName":"n","input":{"x":1}},"approved":true,"providerExecuted":false}`
	var got ToolApprovalResponseContent
	if err := json.Unmarshal([]byte(in), &got); err != nil {
		t.Fatal(err)
	}
	if got.ToolCall.ID != "tc1" || got.ToolCall.ToolName != "n" || !reflect.DeepEqual(got.ToolCall.Arguments, map[string]interface{}{"x": float64(1)}) {
		t.Fatalf("tool call lost: %+v", got.ToolCall)
	}
	if got.ToolCallID != "tc1" || !got.ProviderExecutedSet {
		t.Fatalf("ToolCallID %q ProviderExecutedSet %v", got.ToolCallID, got.ProviderExecutedSet)
	}
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Fatalf("re-marshal differs:\n%s\n%s", out, in)
	}
}
