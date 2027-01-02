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

// TestTSPortH3DecideSpansBothAPIs asserts the rest of the TS case. This one
// checks the wire form of ai.decision.questions: the TS keys
// {"refund":{"type":"boolean","instructions":"Refund?"}}, not the Go field
// names of provider.DecisionQuestion.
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
	spans := rec.Ended()
	if len(spans) == 0 {
		t.Fatal("no decide span ended")
	}
	for _, s := range spans {
		got := h3Attrs(s)["ai.decision.questions"]
		if got != `{"refund":{"type":"boolean","instructions":"Refund?"}}` {
			t.Errorf("%s ai.decision.questions = %v", s.Name(), got)
		}
	}
}
