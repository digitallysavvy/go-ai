package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Every spelling of a static per-tool status: a documented status is honoured,
// an absent entry / nil map / empty status is "not configured" (allow), and
// every other string denies with a reason.
func TestR116revpolicyCustomToolApprovalRows(t *testing.T) {
	rows := []struct {
		name string
		cfg  ToolApprovalConfiguration
		want CustomToolApprovalDecisionType
	}{
		{"nil map", nil, CustomToolApprovalAllow},
		{"empty map", ToolApprovalConfiguration{}, CustomToolApprovalAllow},
		{"absent entry", ToolApprovalConfiguration{"other": "denied"}, CustomToolApprovalAllow},
		{"empty status", ToolApprovalConfiguration{"t": ""}, CustomToolApprovalAllow},
		{"not-applicable", ToolApprovalConfiguration{"t": ai.ToolApprovalStatusNotApplicable}, CustomToolApprovalAllow},
		{"approved", ToolApprovalConfiguration{"t": ai.ToolApprovalStatusApproved}, CustomToolApprovalAllow},
		{"denied", ToolApprovalConfiguration{"t": ai.ToolApprovalStatusDenied}, CustomToolApprovalDeny},
		{"user-approval", ToolApprovalConfiguration{"t": ai.ToolApprovalStatusUserApproval}, CustomToolApprovalRequest},
		{"deny", ToolApprovalConfiguration{"t": "deny"}, CustomToolApprovalDeny},
		{"Denied", ToolApprovalConfiguration{"t": "Denied"}, CustomToolApprovalDeny},
		{"padded", ToolApprovalConfiguration{"t": " denied"}, CustomToolApprovalDeny},
		{"user_approval", ToolApprovalConfiguration{"t": "user_approval"}, CustomToolApprovalDeny},
		{"allow", ToolApprovalConfiguration{"t": "allow"}, CustomToolApprovalDeny},
	}
	for _, r := range rows {
		got := ResolveCustomToolApproval("t", r.cfg)
		if got.Type != r.want {
			t.Errorf("%s: %+v, want %s", r.name, got, r.want)
		}
		if got.Type == CustomToolApprovalDeny && r.cfg["t"] != ai.ToolApprovalStatusDenied && got.Reason == "" {
			t.Errorf("%s: an unknown status denies without a reason", r.name)
		}
	}
}
