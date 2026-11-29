package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS generate-text.ts: `...(toolApprovalStatus.reason != null ? { reason } : {})`
// keeps `reason: ''` on a user-approval request.
func TestR100gen4ApprovalRequestKeepsEmptyReason(t *testing.T) {
	empty, full := "", "why"
	for _, tc := range []struct {
		name   string
		reason *string
		has    bool
		json   string
	}{
		{"absent", nil, false, ""},
		{"empty", &empty, true, `"reason":""`},
		{"given", &full, true, `"reason":"why"`},
	} {
		req := toolApprovalRequestFromToolResult(types.ToolResult{
			ToolCallID: "c1", ApprovalID: "a1",
			ApprovalStatus: types.ToolApprovalStatusUserApproval, ApprovalReason: tc.reason,
		})
		if req.HasReason() != tc.has {
			t.Fatalf("%s: HasReason=%v want %v", tc.name, req.HasReason(), tc.has)
		}
		b, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if tc.json == "" && strings.Contains(string(b), `"reason"`) {
			t.Fatalf("%s: reason present: %s", tc.name, b)
		}
		if tc.json != "" && !strings.Contains(string(b), tc.json) {
			t.Fatalf("%s: want %s in %s", tc.name, tc.json, b)
		}
	}
}
