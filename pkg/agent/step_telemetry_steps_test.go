package agent

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type stepStepsRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu         sync.Mutex
	stepStarts []telemetry.TelemetryStepStartEvent
	stepErrs   []telemetry.TelemetryErrorEvent
}

func (r *stepStepsRecorder) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	r.mu.Lock()
	r.stepStarts = append(r.stepStarts, e)
	r.mu.Unlock()
	return ctx
}

func (r *stepStepsRecorder) OnStepError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.mu.Lock()
	r.stepErrs = append(r.stepErrs, e)
	r.mu.Unlock()
}

// The agent loop's telemetry step start event carries the previous steps and
// its step error event the step's contexts and previous steps, all restricted
// to the included keys (TS restricted telemetry dispatcher).
func TestLoopTelemetryStepStartAndErrorCarryRestrictedStepsAndContexts(t *testing.T) {
	boom := errors.New("step failure")
	calls := 0
	model := &testutil.MockLanguageModel{ToolSupport: true, DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		calls++
		if calls == 1 {
			return &types.GenerateResult{Text: "Hello", FinishReason: types.FinishReasonToolCalls,
				ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}}, nil
		}
		return nil, boom
	}}
	rec := &stepStepsRecorder{}
	rc := map[string]interface{}{"userId": "user-123", "requestId": "request-123"}
	_, err := NewToolLoopAgent(AgentConfig{
		Model: model,
		Tools: []types.Tool{{Name: "t", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "r", nil
			}}},
		StopWhen:       []ai.StopCondition{ai.IsStepCount(3)},
		RuntimeContext: rc,
		Telemetry: &telemetry.Options{IncludeRuntimeContext: map[string]bool{"requestId": true},
			Integrations: []telemetry.TelemetryIntegration{rec}},
	}).GenerateAgent(context.Background(), AgentGenerateOptions{Prompt: "go"})
	if err == nil {
		t.Fatal("expected the second step to fail")
	}
	want := map[string]interface{}{"requestId": "request-123"}
	if len(rec.stepStarts) != 2 || len(rec.stepStarts[0].Steps) != 0 || len(rec.stepStarts[1].Steps) != 1 {
		t.Fatalf("step starts = %+v", rec.stepStarts)
	}
	prev := rec.stepStarts[1].Steps[0]
	if prev.Text != "Hello" || !reflect.DeepEqual(prev.RuntimeContext, want) {
		t.Fatalf("previous step = text %q ctx %#v", prev.Text, prev.RuntimeContext)
	}
	if len(rec.stepErrs) != 1 {
		t.Fatalf("step errors = %d", len(rec.stepErrs))
	}
	e := rec.stepErrs[0]
	if !reflect.DeepEqual(e.RuntimeContext, want) || len(e.Steps) != 1 || !reflect.DeepEqual(e.Steps[0].RuntimeContext, want) || !errors.Is(e.Error, boom) {
		t.Fatalf("step error event = %+v", e)
	}
}
