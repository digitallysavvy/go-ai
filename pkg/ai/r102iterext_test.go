package ai_test

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r102iterRuntimeCtx is a value that is not the zero value of any step field.
type r102iterRuntimeCtx struct{ ID string }

// The legacy loop (Execute / GenerateAgent) builds the event and the
// StepResult its basic OnStepEnd receives from the same step: they agree on
// every field.
func TestR102iterStepResultMatchesLegacyLoopStepResult(t *testing.T) {
	t.Parallel()
	p := &stepPairs{}
	a := agent.NewToolLoopAgent(agent.AgentConfig{
		Model:          toolLoopGenerateModel(),
		Tools:          []types.Tool{weatherTool},
		StopWhen:       []ai.StopCondition{ai.StepCountIs(5)},
		RuntimeContext: r102iterRuntimeCtx{ID: "rc"},
		OnStepEnd:      func(s types.StepResult) { p.onStep(context.Background(), s, nil) }, //nolint:staticcheck // SA1019: the legacy callback is under test
		OnStepEndEvent: p.onEvent,
	})
	if _, err := a.Execute(context.Background(), "weather?"); err != nil {
		t.Fatal(err)
	}
	p.check(t, 2)
}

// Rule 2 of the step-end docs on the legacy loop and on the TS-shaped
// Generate / Stream of an agent: which of AgentConfig.OnStepEnd (StepResult
// shape) and OnStepEndEvent run.
func TestR102iterAgentConfigStepResultShapeRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	run := func(t *testing.T, call func(a *agent.ToolLoopAgent) error) []string {
		t.Helper()
		var mu sync.Mutex
		var runs []string
		add := func(s string) {
			mu.Lock()
			runs = append(runs, s)
			mu.Unlock()
		}
		a := agent.NewToolLoopAgent(agent.AgentConfig{
			Model:          textModel("hi"),
			OnStepEnd:      func(types.StepResult) { add("stepresult") }, //nolint:staticcheck // SA1019: the legacy callback is under test
			OnStepEndEvent: func(context.Context, ai.OnStepFinishEvent) { add("event") },
		})
		if err := call(a); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), runs...)
	}
	t.Run("Execute", func(t *testing.T) {
		got := run(t, func(a *agent.ToolLoopAgent) error { _, err := a.Execute(ctx, "p"); return err })
		if len(got) != 2 || got[0] != "stepresult" || got[1] != "event" {
			t.Errorf("ran %v, want [stepresult event]", got)
		}
	})
	t.Run("GenerateAgent", func(t *testing.T) {
		got := run(t, func(a *agent.ToolLoopAgent) error {
			_, err := a.GenerateAgent(ctx, agent.AgentGenerateOptions{Prompt: "p"})
			return err
		})
		if len(got) != 2 || got[0] != "stepresult" || got[1] != "event" {
			t.Errorf("ran %v, want [stepresult event]", got)
		}
	})
	t.Run("Generate", func(t *testing.T) {
		got := run(t, func(a *agent.ToolLoopAgent) error {
			_, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "p"})
			return err
		})
		// Pinned: the StepResult-shaped AgentConfig callbacks belong to the
		// legacy loop; the TS-shaped Generate and Stream run only the event.
		if len(got) != 1 || got[0] != "event" {
			t.Errorf("ran %v, want [event]", got)
		}
	})
	t.Run("Stream", func(t *testing.T) {
		got := run(t, func(a *agent.ToolLoopAgent) error {
			res, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "p"}})
			if err != nil {
				return err
			}
			_, err = res.ReadAll()
			return err
		})
		if len(got) != 1 || got[0] != "event" {
			t.Errorf("ran %v, want [event]", got)
		}
	})
}
