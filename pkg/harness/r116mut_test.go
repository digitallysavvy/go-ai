package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// A configured but empty status means "not set": the call is allowed (the
// default), it is not an unknown status. Kills permission.go
// ResolveCustomToolApproval `ok && s != ""` -> `ok || s != ""`.
func TestR116mutCustomToolApprovalEmptyStatusIsDefault(t *testing.T) {
	got := ResolveCustomToolApproval("t", ToolApprovalConfiguration{"t": ""})
	if got.Type != CustomToolApprovalAllow || got.Reason != "" {
		t.Fatalf("%+v", got)
	}
	if got := ResolveCustomToolApproval("t", ToolApprovalConfiguration{"t": ai.ToolApprovalStatusDenied}); got.Type != CustomToolApprovalDeny {
		t.Fatalf("%+v", got)
	}
}
