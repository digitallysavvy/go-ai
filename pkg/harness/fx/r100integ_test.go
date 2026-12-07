package fx

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TS fx-session.ts stores `reason: approval.reason`: a given "" (ReasonSet)
// is kept, an unset reason is not.
func TestR100integApprovalKeepsGivenEmptyReason(t *testing.T) {
	a := &activeTurn{s: &libfxSession{}, turn: &fxTurnState{}, approvals: map[string]fxApproval{}, wake: make(chan struct{})}
	if err := a.SubmitToolApproval(context.Background(), harness.ToolApprovalSubmission{ApprovalID: "a1", Approved: true, ReasonSet: true}); err != nil {
		t.Fatal(err)
	}
	if err := a.SubmitToolApproval(context.Background(), harness.ToolApprovalSubmission{ApprovalID: "a2", Approved: true}); err != nil {
		t.Fatal(err)
	}
	if r := a.approvals["a1"].Reason; r == nil || *r != "" {
		t.Fatalf("a1 reason = %v, want empty string", r)
	}
	if r := a.approvals["a2"].Reason; r != nil {
		t.Fatalf("a2 reason = %q, want nil", *r)
	}
}
