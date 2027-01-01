package telemetry_test

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func l4RerankModel() *testutil.MockRerankingModel {
	return &testutil.MockRerankingModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoRerankFunc: func(context.Context, *provider.RerankOptions) (*types.RerankResult, error) {
			return &types.RerankResult{Ranking: []types.RerankItem{{Index: 2, RelevanceScore: 0.9}, {Index: 0, RelevanceScore: 0.8}, {Index: 1, RelevanceScore: 0.7}},
				ProviderMetadata: map[string]interface{}{"aProvider": map[string]interface{}{"someResponseKey": "someResponseValue"}},
				Response:         types.RerankResponse{Headers: map[string][]string{"content-type": {"application/json"}}, Body: map[string]interface{}{"id": "123"}}}, nil
		}}
}

func l4Rerank(t *testing.T, tel *telemetry.Options) {
	t.Helper()
	three := 3
	if _, err := ai.Rerank(context.Background(), ai.RerankOptions{Model: l4RerankModel(), Query: "rainy day", TopN: &three, Telemetry: tel,
		Documents: []string{"sunny day at the beach", "rainy day in the city", "cloudy day in the mountains"}}); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with rerank > should record telemetry data when isEnabled is not explicitly set
func TestTSPortH4LegacyRerankDefaultEnabled(t *testing.T) {
	rec, tel := l4Run(t, nil)
	l4Rerank(t, tel)
	l4Check(t, rec, l4Snapshot(t, "rerank > should record telemetry data when isEnabled is not explicitly set"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with rerank > should record telemetry data when enabled (single call path)
func TestTSPortH4LegacyRerankEnabled(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled, o.FunctionID = telemetry.Bool(true), "test-function-id" })
	l4Rerank(t, tel)
	l4Check(t, rec, l4Snapshot(t, "rerank > should record telemetry data when enabled (single call path)"), nil)
}

type l4DecideRecorder struct {
	telemetry.LegacyOpenTelemetry
	mu        *sync.Mutex
	calls     *[][2]string
	callSuper bool
}

func (r l4DecideRecorder) note(kind, op string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.calls = append(*r.calls, [2]string{kind, op})
}

func (r l4DecideRecorder) OnDecideStart(ctx context.Context, e telemetry.DecideStartEvent) context.Context {
	r.note("start", e.OperationID)
	if r.callSuper {
		return r.LegacyOpenTelemetry.OnDecideStart(ctx, e)
	}
	return ctx
}

func (r l4DecideRecorder) OnDecisionModelCallStart(ctx context.Context, e telemetry.DecisionModelCallStartEvent) {
	r.note("model-start", e.OperationID)
	if r.callSuper {
		r.LegacyOpenTelemetry.OnDecisionModelCallStart(ctx, e)
	}
}

func (r l4DecideRecorder) OnDecisionModelCallEnd(ctx context.Context, e telemetry.DecisionModelCallEndEvent) {
	r.note("model-end", e.OperationID)
	if r.callSuper {
		r.LegacyOpenTelemetry.OnDecisionModelCallEnd(ctx, e)
	}
}

func (r l4DecideRecorder) OnDecideEnd(ctx context.Context, e telemetry.DecideEndEvent) {
	r.note("end", e.OperationID)
	if r.callSuper {
		r.LegacyOpenTelemetry.OnDecideEnd(ctx, e)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with decide > honors %s subclass hooks with and without super calls
func TestTSPortH4LegacyDecideSubclassHooks(t *testing.T) {
	// TS runs this for the deprecated experimental_onEvaluate* hooks and the
	// current experimental_onDecide* ones. A Go struct that embeds
	// LegacyOpenTelemetry overrides the current hooks (the integration
	// interface the registry calls); the deprecated OnEvaluate* methods only
	// forward to them, so the "deprecated" half is covered by
	// TestH4LegacyDecideDeprecatedHooksForward.
	for _, callSuper := range []bool{false, true} {
		name := "without super"
		if callSuper {
			name = "with super"
		}
		t.Run(name, func(t *testing.T) {
			rec, tel := l4Run(t, nil)
			var mu sync.Mutex
			var calls [][2]string
			base := tel.Integrations[0].(telemetry.LegacyOpenTelemetry)
			tel.Integrations = []telemetry.TelemetryIntegration{l4DecideRecorder{LegacyOpenTelemetry: base, mu: &mu, calls: &calls, callSuper: callSuper}}
			model := &h3DecisionModel{doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
				return &provider.DecisionResult{Answers: h3DecideAnswers()}, nil
			}}
			if _, err := ai.ExperimentalDecide(context.Background(), ai.DecideOptions{Model: model, State: "Please refund me",
				Questions: map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?"}}, Telemetry: tel}); err != nil {
				t.Fatal(err)
			}
			want := [][2]string{{"start", "ai.decide"}, {"model-start", "ai.decide.doDecide"}, {"model-end", "ai.decide.doDecide"}, {"end", "ai.decide"}}
			if !reflect.DeepEqual(calls, want) {
				t.Errorf("hook calls = %v, want %v", calls, want)
			}
			wantSpans := 0
			if callSuper {
				wantSpans = 2
			}
			if n := len(rec.Started()); n != wantSpans {
				t.Fatalf("spans = %d, want %d", n, wantSpans)
			}
			for _, s := range rec.Started() {
				if s.EndTime().IsZero() {
					t.Errorf("span %s was not ended", s.Name())
				}
			}
		})
	}
}

// The deprecated OnEvaluate* methods forward to the OnDecide* ones, so an
// integration that calls them reaches the same spans. This is the Go form of
// the "deprecated" half of the TS subclass case: Go has no virtual dispatch,
// so an override of a deprecated name is not seen by the registry.
func TestH4LegacyDecideDeprecatedHooksForward(t *testing.T) {
	rec, tel := l4Run(t, nil)
	li := tel.Integrations[0].(telemetry.LegacyOpenTelemetry)
	settings := &telemetry.Settings{IsEnabled: telemetry.Bool(true)}
	start := telemetry.EvaluateStartEvent{Settings: settings, OperationID: "ai.decide", CallID: "c1"}
	modelStart := telemetry.EvaluationModelCallStartEvent{Settings: settings, OperationID: "ai.decide.doDecide", CallID: "c1"}
	var modelEnd telemetry.EvaluationModelCallEndEvent
	modelEnd.DecisionModelCallStartEvent = modelStart
	var end telemetry.EvaluateEndEvent
	end.DecideStartEvent = start
	ctx := li.OnEvaluateStart(context.Background(), start)
	li.OnEvaluationModelCallStart(ctx, modelStart)
	li.OnEvaluationModelCallEnd(ctx, modelEnd)
	li.OnEvaluateEnd(ctx, end)
	var names []string
	for _, s := range rec.Started() {
		names = append(names, s.Name())
		if s.EndTime().IsZero() {
			t.Errorf("span %s was not ended", s.Name())
		}
	}
	if !reflect.DeepEqual(names, []string{"ai.decide", "ai.decide.doDecide"}) {
		t.Errorf("spans = %v", names)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with decide > serializes decision image bytes with recordInputs=%s
func TestTSPortH4LegacyDecideImageBytes(t *testing.T) {
	for _, recordInputs := range []bool{true, false} {
		t.Run(map[bool]string{true: "recordInputs true", false: "recordInputs false"}[recordInputs], func(t *testing.T) {
			rec, tel := l4Run(t, func(o *telemetry.Options) { o.RecordInputs = telemetry.Bool(recordInputs) })
			model := &h3DecisionModel{doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
				return &provider.DecisionResult{Answers: map[string]provider.DecisionAnswer{"visible": {Type: "boolean", Probability: h3Prob(0.9)}}}, nil
			}}
			if _, err := ai.ExperimentalDecide(context.Background(), ai.DecideOptions{Model: model,
				State:     []provider.DecisionStatePart{{Type: "file", File: &types.FileContent{Data: []byte{0x89, 0x50, 0x4e, 0x47, 0xff, 0xff}, MediaType: "image/png"}}},
				Questions: map[string]provider.DecisionQuestion{"visible": {Type: "boolean", Instructions: "Is the product visible?"}}, Telemetry: tel}); err != nil {
				t.Fatal(err)
			}
			if len(rec.Started()) != 2 {
				t.Fatalf("spans = %d, want 2", len(rec.Started()))
			}
			for _, s := range rec.Started() {
				var got interface{}
				for _, kv := range s.Attributes() {
					if kv.Key == "ai.decision.state" {
						got = kv.Value.AsString()
					}
				}
				if recordInputs {
					if got != `[{"type":"file","mediaType":"image/png","data":"iVBOR///"}]` {
						t.Errorf("%s ai.decision.state = %v", s.Name(), got)
					}
				} else if got != nil {
					t.Errorf("%s recorded ai.decision.state = %v", s.Name(), got)
				}
			}
		})
	}
}

func TestH4LegacyDecideInputsOutputsUsage(t *testing.T) {
	for _, api := range []string{"current", "deprecated"} {
		t.Run(api, func(t *testing.T) {
			rec, tel := l4Run(t, nil)
			in, out := 12, 2
			model := &h3DecisionModel{doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
				return &provider.DecisionResult{Answers: h3DecideAnswers(), Usage: &provider.DecisionUsage{InputTokens: &in, OutputTokens: &out}}, nil
			}}
			opts := ai.DecideOptions{Model: model, State: map[string]interface{}{"message": "Please refund me"},
				Questions: map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?"}}, Telemetry: tel}
			var err error
			if api == "current" {
				_, err = ai.ExperimentalDecide(context.Background(), opts)
			} else {
				_, err = ai.ExperimentalEvaluate(context.Background(), opts) //nolint:staticcheck // TS experimental_evaluate parity
			}
			if err != nil {
				t.Fatal(err)
			}
			// All but ai.decision.questions, which the red test pins: the Go
			// DecisionQuestion has no JSON tags, so it is written with Go field names.
			l4Check(t, rec, l4Snapshot(t, "decide > records decision inputs, outputs, and usage through the current API"), map[int]map[string]interface{}{
				0: {"ai.decision.questions": l4Ignore}, 1: {"ai.decision.questions": l4Ignore}})
		})
	}
}
