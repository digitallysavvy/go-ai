package types

import (
	"encoding/json"
	"strings"
	"testing"
)

// A decoded tool-approval-request part with `"reason":""` keeps the empty
// reason as given (TS keeps the defined property); a part without it does not.
func TestR100integApprovalRequestDecodeKeepsEmptyReason(t *testing.T) {
	var req ToolApprovalRequestContent
	if err := json.Unmarshal([]byte(`{"approvalId":"a","toolCallId":"c","reason":""}`), &req); err != nil {
		t.Fatal(err)
	}
	if !req.HasReason() || req.ApprovalID != "a" || req.ToolCallID != "c" {
		t.Fatalf("decoded = %+v", req)
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"reason":""`) {
		t.Fatalf("re-marshaled = %s", b)
	}
	var plain ToolApprovalRequestContent
	if err := json.Unmarshal([]byte(`{"approvalId":"a","toolCallId":"c"}`), &plain); err != nil {
		t.Fatal(err)
	}
	if plain.HasReason() {
		t.Fatalf("absent reason decoded as given: %+v", plain)
	}
}
