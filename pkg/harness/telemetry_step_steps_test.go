package harness

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

type stepStartStepsIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu    sync.Mutex
	steps [][]types.StepResult
}

func (c *stepStartStepsIntegration) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	c.mu.Lock()
	c.steps = append(c.steps, e.Steps)
	c.mu.Unlock()
	return ctx
}

// The telemetry step start event carries the turn's completed steps (TS
// GenerateTextStepStartEvent.steps), as the OnStepStart callback does: none
// for the first step, the first step for the second.
func TestAgent_TelemetryStepStartCarriesPreviousSteps(t *testing.T) {
	rec := &stepStartStepsIntegration{}
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{
				&StreamStartPart{},
				&TextDeltaPart{ID: "t1", Delta: "one"},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)},
				&TextDeltaPart{ID: "t2", Delta: "two"},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(2, 2)},
			}
		},
	})
	a, err := NewAgent(AgentSettings{
		Harness:   mock.harness,
		Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{rec}},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "hi", HarnessSession: session}); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.steps) != 2 {
		t.Fatalf("step start events = %d, want 2", len(rec.steps))
	}
	if len(rec.steps[0]) != 0 {
		t.Fatalf("first step start carries %d steps, want 0", len(rec.steps[0]))
	}
	if len(rec.steps[1]) != 1 || rec.steps[1][0].Text != "one" {
		t.Fatalf("second step start steps = %+v, want the first step (text %q)", rec.steps[1], "one")
	}
}
