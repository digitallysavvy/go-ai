package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// An unknown approval status (a typo for "denied") must not allow the call.
func TestR115revrestUnknownCustomToolApprovalStatusDenies(t *testing.T) {
	for _, status := range []string{"deny", "Denied", "no", "approve"} {
		got := ResolveCustomToolApproval("t", ToolApprovalConfiguration{"t": ai.ToolApprovalStatus(status)})
		if got.Type != CustomToolApprovalDeny {
			t.Fatalf("status %q: %+v, want deny", status, got)
		}
	}
	if got := ResolveCustomToolApproval("t", ToolApprovalConfiguration{"t": "approved"}); got.Type != CustomToolApprovalAllow {
		t.Fatalf("approved: %+v", got)
	}
	if got := ResolveCustomToolApproval("other", ToolApprovalConfiguration{"t": "denied"}); got.Type != CustomToolApprovalAllow {
		t.Fatalf("absent: %+v", got)
	}
}
