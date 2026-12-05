package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The hand-built single-step read (readAllLegacy, the second StreamText end
// site) fills the root end event from its one step like processStream does:
// steps, final step, reasoning text and response messages.
func TestR101integLegacyReadEndEventCarriesFinalStepFields(t *testing.T) {
	rec := &r101tel2Recorder{}
	r := &StreamTextResult{
		stream: testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeReasoningStart, ID: "r1"},
			{Type: provider.ChunkTypeReasoning, ID: "r1", Reasoning: "think"},
			{Type: provider.ChunkTypeReasoningEnd, ID: "r1"},
			{Type: provider.ChunkTypeText, Text: "done"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		}),
		telemetrySettings: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}},
		telemetryCtx:      context.Background(),
	}
	if _, err := r.ReadAll(); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.ends) != 1 {
		t.Fatalf("%d end events, want 1", len(rec.ends))
	}
	e := rec.ends[0]
	if len(e.Steps) != 1 || e.FinalStep == nil || e.FinalStep.StepNumber != e.Steps[0].StepNumber {
		t.Fatalf("steps = %d, final step = %v", len(e.Steps), e.FinalStep)
	}
	if e.ReasoningText != "think" {
		t.Errorf("reasoning text = %q, want think", e.ReasoningText)
	}
	if len(e.ResponseMessages) == 0 {
		t.Errorf("response messages empty")
	}
}
