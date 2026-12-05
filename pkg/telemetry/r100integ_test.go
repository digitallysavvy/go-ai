package telemetry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS gen-ai-format-messages.ts writes `reason: part.reason` on the
// tool_approval_request part: JSON keeps a given "" and drops an undefined
// reason.
func TestR100integApprovalRequestSemConvKeepsGivenEmptyReason(t *testing.T) {
	part := toolApprovalRequestToSemConv(types.ToolApprovalRequestContent{ApprovalID: "a", ToolCallID: "c", ReasonSet: true})
	if r, ok := part["reason"]; !ok || r != "" {
		t.Fatalf("given empty: part = %v", part)
	}
	part = toolApprovalRequestToSemConv(types.ToolApprovalRequestContent{ApprovalID: "a", ToolCallID: "c"})
	if _, ok := part["reason"]; ok {
		t.Fatalf("unset: part = %v", part)
	}
}
