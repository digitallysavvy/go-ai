package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS validateExtractionInput: `referenceDate !== undefined && !isDate(...)`.
// A given "" (ReferenceDateSet) is not a date and fails before the model is
// called; an unset "" is no reference date.
func TestR100integExtractGivenEmptyReferenceDateFailsValidation(t *testing.T) {
	calls := 0
	model := &testutil.MockExtractionModel{
		DoExtractFunc: func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
			calls++
			return &provider.ExtractionResult{Answers: port2genExtractAnswers()}, nil
		},
	}
	_, err := port2genExtract(t, ExtractOptions{
		Model: model, State: port2genExtractState, Fields: port2genExtractFields(),
		ReferenceDate: "", ReferenceDateSet: true,
	})
	if !providererrors.IsInvalidArgumentError(err) || !strings.Contains(err.Error(), "referenceDate") {
		t.Fatalf("err = %v, want invalid referenceDate", err)
	}
	if calls != 0 {
		t.Fatalf("model called %d times", calls)
	}
	if _, err := port2genExtract(t, ExtractOptions{
		Model: model, State: port2genExtractState, Fields: port2genExtractFields(),
	}); err != nil {
		t.Fatalf("unset reference date: %v", err)
	}
}

// The given flag reaches the model with a valid date.
func TestR100integExtractReferenceDateSetReachesTheModel(t *testing.T) {
	var got provider.ExtractionCallOptions
	model := &testutil.MockExtractionModel{
		DoExtractFunc: func(_ context.Context, o provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
			got = o
			return &provider.ExtractionResult{Answers: port2genExtractAnswers()}, nil
		},
	}
	if _, err := port2genExtract(t, ExtractOptions{
		Model: model, State: port2genExtractState, Fields: port2genExtractFields(),
		ReferenceDate: "2026-11-18", ReferenceDateSet: true,
	}); err != nil {
		t.Fatal(err)
	}
	if got.ReferenceDate != "2026-11-18" || !got.ReferenceDateSet || !got.HasReferenceDate() {
		t.Fatalf("call options = %q %v", got.ReferenceDate, got.ReferenceDateSet)
	}
}

// TS event.response?.id / ?.modelId: a reported "" reaches the extraction
// model-call end event as a value; an unreported one stays absent.
func TestR100integExtractModelCallEndCarriesResponseIDPresence(t *testing.T) {
	for _, tc := range []struct {
		name             string
		resp             *provider.ExtractionResponseInfo
		wantID, wantModl bool
	}{
		{"reported empty", &provider.ExtractionResponseInfo{IDSet: true, ModelIDSet: true}, true, true},
		{"not reported", &provider.ExtractionResponseInfo{}, false, false},
		{"non-empty", &provider.ExtractionResponseInfo{ID: "r", ModelID: "m"}, true, true},
		{"no response", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &port2genExtractIntegration{}
			model := port2genExtractModel(&provider.ExtractionResult{Answers: port2genExtractAnswers(), Response: tc.resp})
			if _, err := port2genExtract(t, ExtractOptions{
				Model: model, State: port2genExtractState, Fields: port2genExtractFields(),
				ExperimentalTelemetry: port2genTelemetry(mock, nil),
			}); err != nil {
				t.Fatal(err)
			}
			mock.mu.Lock()
			defer mock.mu.Unlock()
			end := mock.mcEnds[0]
			if end.ResponseIDSet != tc.wantID || end.ResponseModelIDSet != tc.wantModl {
				t.Fatalf("ResponseIDSet=%v ResponseModelIDSet=%v, want %v %v", end.ResponseIDSet, end.ResponseModelIDSet, tc.wantID, tc.wantModl)
			}
		})
	}
}
