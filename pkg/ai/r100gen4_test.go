package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS generate-text.ts: `...(toolApprovalStatus.reason != null ? { reason } : {})`
// keeps `reason: ”` on a user-approval request.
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

// decide.ts destructures `providerOptions = {}`: the model gets an empty
// object when the caller passed none.
func TestR100gen4DecideDefaultsProviderOptionsToEmptyObject(t *testing.T) {
	model := stateTestModel()
	if _, err := ExperimentalDecide(context.Background(), DecideOptions{
		Model: model, Questions: stateTestQuestions(), State: "x",
	}); err != nil {
		t.Fatal(err)
	}
	if len(model.calls) != 1 || model.calls[0].ProviderOptions == nil || len(model.calls[0].ProviderOptions) != 0 {
		t.Fatalf("provider options = %#v, want an empty map", model.calls[0].ProviderOptions)
	}
}

// WorkflowAgent stream-mode total: addLanguageModelUsage over the steps, with
// token details kept and unreported counts nil.
func TestR100gen4StreamModeUsageAddsStepUsageWithoutInventingCounts(t *testing.T) {
	in := int64(3)
	got := streamModeUsage([]types.StepResult{{Usage: types.Usage{InputTokens: &in}}, {Usage: types.Usage{InputTokens: &in}}})
	if got.InputTokens == nil || *got.InputTokens != 6 {
		t.Fatalf("input = %v", got.InputTokens)
	}
	if got.OutputTokens != nil || got.TotalTokens != nil {
		t.Fatalf("unreported counts must stay nil: out=%v total=%v", got.OutputTokens, got.TotalTokens)
	}
}
