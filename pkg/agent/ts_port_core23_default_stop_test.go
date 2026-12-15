package agent

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const core23DSC = "packages/ai/src/agent/default-stop-condition.test.ts"

// core23StopModel is the TS default-stop-condition mock: every step is a tool call to `test`
// (id call-<step>, input {}) until finishAtStep, where it answers "done" with stop. Provider
// "mock-provider", model "mock-model-id".
type core23StopModel struct {
	functionalAgentLanguageModel
	step         int32
	finishAtStep int32 // 0 = never
}

func (m *core23StopModel) Provider() string { return "mock-provider" }
func (m *core23StopModel) ModelID() string  { return "mock-model-id" }

func newCore23StopModel(finishAt int) *core23StopModel {
	m := &core23StopModel{finishAtStep: int32(finishAt)}
	m.doGenerate = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		step := atomic.AddInt32(&m.step, 1)
		if step == m.finishAtStep {
			return &types.GenerateResult{Text: "done", Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop}, nil
		}
		return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: fmt.Sprintf("call-%d", step), ToolName: "test", RawArguments: "{}"}}, FinishReason: types.FinishReasonToolCalls}, nil
	}
	m.doStream = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		step := atomic.AddInt32(&m.step, 1)
		if step == m.finishAtStep {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "text"}, {Type: provider.ChunkTypeText, ID: "text", Text: "done"}, {Type: provider.ChunkTypeTextEnd, ID: "text"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: fmt.Sprintf("call-%d", step), ToolName: "test", RawArguments: "{}"}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
		}), nil
	}
	return m
}

func core23StopTool() types.Tool {
	return types.Tool{Name: "test", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "result", nil
		}}
}

// core23RunStop runs the agent through agent.generate (stream=false) or agent.stream (true) and
// returns the number of steps.
func core23RunStop(t *testing.T, stream bool, finishAt int, cfg AgentConfig) int {
	t.Helper()
	cfg.Model = newCore23StopModel(finishAt)
	if cfg.Tools == nil {
		cfg.Tools = []types.Tool{core23StopTool()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a := NewToolLoopAgent(cfg)
	prompt := "Call the test tool."
	if !stream {
		res, err := a.Generate(ctx, AgentGenerateOptions{Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		return len(res.Steps)
	}
	res, err := a.Stream(ctx, AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{Prompt: prompt}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Close() }()
	if err := res.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	return len(res.Steps())
}

// core23EachMethod runs fn for TS methods agent.generate and agent.stream (limit 20). The
// generateText / streamText methods of the TS describe.each are not agent code.
func core23EachMethod(t *testing.T, fn func(t *testing.T, stream bool)) {
	for _, m := range []struct {
		name   string
		stream bool
	}{{"agent.generate", false}, {"agent.stream", true}} {
		t.Run(m.name, func(t *testing.T) { fn(t, m.stream) })
	}
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > warns only for the agent when the default limit prevents another tool round
func TestTSPortCore23DefaultStopWarnsAtLimit(t *testing.T) {
	core23EachMethod(t, func(t *testing.T, stream bool) {
		warnings := captureWarnings(t)
		if n := core23RunStop(t, stream, 0, AgentConfig{}); n != 20 {
			t.Fatalf("steps = %d, want 20", n)
		}
		got := warnings()
		if len(got) != 1 || got[0].Provider != "mock-provider" || got[0].Model != "mock-model-id" || len(got[0].Warnings) != 1 {
			t.Fatalf("warnings = %#v, want exactly one for mock-provider/mock-model-id", got)
		}
		w := got[0].Warnings[0]
		// TS names the option stopWhen; the Go field is StopWhen (documented naming difference), and
		// the step helper is IsStepCount.
		if w.Type != "other" || !strings.Contains(w.Message, "IsStepCount(20)") || !strings.Contains(w.Message, "StopWhen") {
			t.Fatalf("warning = %#v", w)
		}
	})
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > does not warn when the model finishes naturally on step %s
func TestTSPortCore23DefaultStopNoWarnWhenFinishes(t *testing.T) {
	core23EachMethod(t, func(t *testing.T, stream bool) {
		for _, step := range []int{1, 20} {
			t.Run(fmt.Sprintf("step-%d", step), func(t *testing.T) {
				warnings := captureWarnings(t)
				if n := core23RunStop(t, stream, step, AgentConfig{}); n != step {
					t.Fatalf("steps = %d, want %d", n, step)
				}
				if got := warnings(); len(got) != 0 {
					t.Fatalf("warnings = %#v, want none", got)
				}
			})
		}
	})
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > does not warn when a tool has no execute function
func TestTSPortCore23DefaultStopNoWarnWithoutExecute(t *testing.T) {
	core23EachMethod(t, func(t *testing.T, stream bool) {
		warnings := captureWarnings(t)
		noExec := types.Tool{Name: "test", Parameters: map[string]interface{}{"type": "object"}}
		if n := core23RunStop(t, stream, 0, AgentConfig{Tools: []types.Tool{noExec}}); n != 1 {
			t.Fatalf("steps = %d, want 1", n)
		}
		if got := warnings(); len(got) != 0 {
			t.Fatalf("warnings = %#v, want none", got)
		}
	})
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > does not warn when a tool needs approval
func TestTSPortCore23DefaultStopNoWarnWithApproval(t *testing.T) {
	core23EachMethod(t, func(t *testing.T, stream bool) {
		warnings := captureWarnings(t)
		tl := core23StopTool()
		tl.ToolApproval = true // TS needsApproval: true
		if n := core23RunStop(t, stream, 0, AgentConfig{Tools: []types.Tool{tl}}); n != 1 {
			t.Fatalf("steps = %d, want 1", n)
		}
		if got := warnings(); len(got) != 0 {
			t.Fatalf("warnings = %#v, want none", got)
		}
	})
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > does not warn for an explicit default limit (array: %s)
func TestTSPortCore23DefaultStopNoWarnExplicitLimit(t *testing.T) {
	// Go StopWhen is always a slice, so only the TS `array: true` form is expressible; the
	// single-condition `array: false` form has no Go input and is not asserted.
	core23EachMethod(t, func(t *testing.T, stream bool) {
		warnings := captureWarnings(t)
		if n := core23RunStop(t, stream, 0, AgentConfig{StopWhen: []ai.StopCondition{ai.IsStepCount(20)}}); n != 20 {
			t.Fatalf("steps = %d, want 20", n)
		}
		if got := warnings(); len(got) != 0 {
			t.Fatalf("warnings = %#v, want none", got)
		}
	})
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > evaluates a custom condition only once per step
func TestTSPortCore23DefaultStopCustomOncePerStep(t *testing.T) {
	core23EachMethod(t, func(t *testing.T, stream bool) {
		warnings := captureWarnings(t)
		var calls int32
		inner := ai.IsStepCount(2)
		stop := func(s ai.StopConditionState) string {
			atomic.AddInt32(&calls, 1)
			return inner(s)
		}
		if n := core23RunStop(t, stream, 0, AgentConfig{StopWhen: []ai.StopCondition{stop}}); n != 2 {
			t.Fatalf("steps = %d, want 2", n)
		}
		if c := atomic.LoadInt32(&calls); c != 2 {
			t.Fatalf("condition calls = %d, want 2", c)
		}
		if got := warnings(); len(got) != 0 {
			t.Fatalf("warnings = %#v, want none", got)
		}
	})
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > respects disabled warning logging
func TestTSPortCore23DefaultStopRespectsDisabledLogging(t *testing.T) {
	// TS stubs AI_SDK_LOG_WARNINGS=false and also spies console.warn; Go has ai.DisableLogWarnings
	// (the custom logger installed first is never called). The console.warn spy has no Go analog
	// beyond that: the Go default logger writes through the same disabled switch.
	core23EachMethod(t, func(t *testing.T, stream bool) {
		warnings := captureWarnings(t)
		ai.DisableLogWarnings()
		if n := core23RunStop(t, stream, 0, AgentConfig{}); n != 20 {
			t.Fatalf("steps = %d, want 20", n)
		}
		if got := warnings(); len(got) != 0 {
			t.Fatalf("warnings = %#v, want none", got)
		}
	})
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > does not warn when prepareCall replaces the default limit
func TestTSPortCore23DefaultStopNoWarnPrepareCallReplaces(t *testing.T) {
	core23EachMethod(t, func(t *testing.T, stream bool) {
		warnings := captureWarnings(t)
		cfg := AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
			c.StopWhen = []ai.StopCondition{ai.IsStepCount(20)}
			return c
		}}
		if n := core23RunStop(t, stream, 0, cfg); n != 20 {
			t.Fatalf("steps = %d, want 20", n)
		}
		if got := warnings(); len(got) != 0 {
			t.Fatalf("warnings = %#v, want none", got)
		}
	})
}

// TS: packages/ai/src/agent/default-stop-condition.test.ts :: default stop condition: $method > preserves the default warning through prepareCall
func TestTSPortCore23DefaultStopWarnPreservedThroughPrepareCall(t *testing.T) {
	core23EachMethod(t, func(t *testing.T, stream bool) {
		warnings := captureWarnings(t)
		cfg := AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig { return c }}
		if n := core23RunStop(t, stream, 0, cfg); n != 20 {
			t.Fatalf("steps = %d, want 20", n)
		}
		if got := warnings(); len(got) != 1 {
			t.Fatalf("warnings = %d, want exactly 1: %#v", len(got), got)
		}
	})
}
