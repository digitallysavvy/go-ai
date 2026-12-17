//go:build tsportred

package telemetry_test

import (
	"context"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with decide > creates decision spans through the %s API (ai.decision.questions)
//
// RED: ExperimentalDecide hands the telemetry event the Go provider.DecisionQuestion
// values, which have no JSON tags, so ai.decision.questions reads
// {"refund":{"Type":"boolean","Instructions":"Refund?","Criteria":null}}
// where TS records {"refund":{"type":"boolean","instructions":"Refund?"}}.
// The fix belongs in pkg/ai/decide.go or on provider.DecisionQuestion (not in
// this package's ownership); see the report's change requests.
func TestTSPortH3DecideQuestionsAttributeWireForm(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	model := &h3DecisionModel{doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
		return &provider.DecisionResult{Answers: h3DecideAnswers()}, nil
	}}
	_, err := ai.ExperimentalDecide(context.Background(), ai.DecideOptions{Model: model, State: "Please refund me",
		Questions: map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?"}},
		Telemetry: &ai.TelemetrySettings{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{
			telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t"), ExperimentalDecision: true})}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range rec.Ended() {
		got := h3Attrs(s)["ai.decision.questions"]
		if got != `{"refund":{"type":"boolean","instructions":"Refund?"}}` {
			t.Errorf("%s ai.decision.questions = %v", s.Name(), got)
		}
	}
}
