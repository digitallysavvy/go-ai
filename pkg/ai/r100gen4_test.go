package ai

import (
	"context"
	"encoding/json"
	"errors"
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

// CR r100 stream2: TS logs a step's prompt warnings after the prompt
// conversion succeeded, so a failing conversion logs none.
func TestR100gen4PromptWarningsNotLoggedWhenConversionFails(t *testing.T) {
	msg := r86genImageMessage(1)
	msg.Content = append(msg.Content, types.FileContent{
		MediaType: "image/png",
		FileData:  types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.png"},
	})
	var got []LogWarningsOptions
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    portgenWarnModel(nil),
		Messages: []types.Message{msg},
		ExperimentalDownload: func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
			return nil, errors.New("download failed")
		},
		OnWarning: func(o LogWarningsOptions) { got = append(got, o) },
	})
	if err == nil {
		t.Fatal("expected the conversion to fail")
	}
	if len(got) != 0 {
		t.Fatalf("warnings logged for a failed conversion: %+v", got)
	}
}
