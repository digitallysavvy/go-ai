package agent

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type loopReasoningRec struct {
	telemetry.NoopTelemetryIntegration
	mu  sync.Mutex
	got []*types.ReasoningLevel
}

func (r *loopReasoningRec) OnLanguageModelCallStart(ctx context.Context, e telemetry.LanguageModelCallStartEvent) context.Context {
	r.mu.Lock()
	r.got = append(r.got, e.Reasoning)
	r.mu.Unlock()
	return ctx
}

// The loop's telemetry model-call-start event carries the call's reasoning
// setting (nil when the call sets none).
func TestLoopTelemetryModelCallStartCarriesReasoning(t *testing.T) {
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
	}}
	high := types.ReasoningHigh
	for _, tc := range []struct {
		name string
		set  *types.ReasoningLevel
	}{{"set", &high}, {"unset", nil}} {
		rec := &loopReasoningRec{}
		a := NewToolLoopAgent(AgentConfig{
			Model:     model,
			Reasoning: tc.set,
			Telemetry: &ai.TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{rec}},
		})
		if _, err := a.Execute(context.Background(), "go"); err != nil {
			t.Fatal(err)
		}
		if len(rec.got) != 1 {
			t.Fatalf("%s: %d events", tc.name, len(rec.got))
		}
		g := rec.got[0]
		if (g == nil) != (tc.set == nil) || (g != nil && *g != *tc.set) {
			t.Errorf("%s: Reasoning = %v, want %v", tc.name, g, tc.set)
		}
	}
}
