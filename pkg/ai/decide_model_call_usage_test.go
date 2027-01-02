package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Ruling 31 (TS decide.test.ts "telemetry > emits operation and model-call
// lifecycle events", lines 736-749): the model-call end event carries the
// model's usage as returned ({inputTokens, outputTokens}); the total appears
// only on the decide end event.
func TestExperimentalDecideModelCallEndCarriesNoTotalUsage(t *testing.T) {
	t.Parallel()
	questions, model := decideTelemetryFixture()
	mock := &mockDecideDispatchIntegration{}
	_, err := ExperimentalDecide(context.Background(), DecideOptions{
		Model:     model,
		State:     "text",
		Questions: questions,
		Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{mock}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mock.mu.Lock()
	defer mock.mu.Unlock()
	m := mock.decisionModelEnd
	if m == nil || m.Usage.InputTokens == nil || *m.Usage.InputTokens != 3 || m.Usage.OutputTokens == nil || *m.Usage.OutputTokens != 7 {
		t.Fatalf("model-call end usage = %+v", m)
	}
	if m.Usage.TotalTokens != nil {
		t.Fatalf("model-call end TotalTokens = %d, want unset", *m.Usage.TotalTokens)
	}
	e := mock.decideEnd
	if e == nil || e.Usage.TotalTokens == nil || *e.Usage.TotalTokens != 10 {
		t.Fatalf("decide end usage = %+v, want total 10", e)
	}
}
