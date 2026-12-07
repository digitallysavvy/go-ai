package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Host-tool status: only the recognised statuses (and an unset entry) allow;
// every other spelling of a status word denies with a reason, for every tool name.
func TestR117policyHostToolStatus(t *testing.T) {
	words := []string{"approved", "denied", "user-approval", "not-applicable", "", "deny", "allow", "Approved", "APPROVED", " approved", "approved ", "approved\n", "approved\x00", "denied\u200b", "\u0430pproved", "not applicable"}
	want := map[string]CustomToolApprovalDecisionType{"approved": CustomToolApprovalAllow, "not-applicable": CustomToolApprovalAllow, "": CustomToolApprovalAllow, "denied": CustomToolApprovalDeny, "user-approval": CustomToolApprovalRequest}
	for _, w := range words {
		for _, name := range []string{"t", "", "u", "constructor", "__proto__"} {
			d := ResolveCustomToolApproval(name, ToolApprovalConfiguration{"t": ai.ToolApprovalStatus(w)})
			exp, known := want[w]
			if name != "t" {
				exp, known = CustomToolApprovalAllow, true
			}
			if known && d.Type != exp {
				t.Errorf("%q/%q: %v want %v", name, w, d.Type, exp)
			}
			if !known && (d.Type != CustomToolApprovalDeny || d.Reason == "") {
				t.Errorf("%q/%q: unknown word gave %v %q", name, w, d.Type, d.Reason)
			}
		}
	}
	if d := ResolveCustomToolApproval("t", nil); d.Type != CustomToolApprovalAllow {
		t.Error("nil config")
	}
}
