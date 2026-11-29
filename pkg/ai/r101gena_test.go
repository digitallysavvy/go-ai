package ai

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS extract.ts `response: {...result.response, timestamp: result.response?.
// timestamp ?? new Date(), modelId: result.response?.modelId ?? model.modelId}`:
// a model that reports an empty id or an empty modelId keeps the "" in the
// result and the onEnd event; an unreported one falls back to the model's ID
// and has no id.
func TestR101genaExtractResponseKeepsReportedEmptyIDAndModelID(t *testing.T) {
	stamp := time.Date(2026, 11, 20, 1, 2, 3, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		resp        *provider.ExtractionResponseInfo
		wantModelID string
		wantID      string
		wantIDSet   bool
		wantHasID   bool
	}{
		{"reported empty", &provider.ExtractionResponseInfo{Timestamp: stamp, IDSet: true, ModelIDSet: true}, "", "", true, true},
		{"not reported", &provider.ExtractionResponseInfo{Timestamp: stamp}, "mock-extraction", "", false, false},
		{"no response", nil, "mock-extraction", "", false, false},
		{"non-empty", &provider.ExtractionResponseInfo{Timestamp: stamp, ID: "r", ModelID: "m"}, "m", "r", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := port2genExtractModel(&provider.ExtractionResult{Answers: port2genExtractAnswers(), Response: tc.resp})
			var onEnd ExtractOnEndEvent
			result, err := port2genExtract(t, ExtractOptions{
				Model: model, State: port2genExtractState, Fields: port2genExtractFields(),
				OnEnd: func(e ExtractOnEndEvent) { onEnd = e },
			})
			if err != nil {
				t.Fatal(err)
			}
			wantModelID := tc.wantModelID
			if wantModelID == "mock-extraction" {
				wantModelID = model.ModelID()
			}
			for name, r := range map[string]ExtractResponse{"result": result.Response, "onEnd": onEnd.Response} {
				if r.ModelID != wantModelID || r.ID != tc.wantID || r.IDSet != tc.wantIDSet || r.HasID() != tc.wantHasID {
					t.Fatalf("%s response = %+v, want modelId %q id %q set %v", name, r, wantModelID, tc.wantID, tc.wantIDSet)
				}
			}
		})
	}
}
