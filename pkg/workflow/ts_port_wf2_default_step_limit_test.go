package workflow

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent-default-step-limit.test.ts and
// its integration test. TS also runs ToolLoopAgent and expects the same
// warning text; the Go port asserts the warning text TS ToolLoopAgent logs,
// with Go's condition name IsStepCount(20) as the one Go idiom difference.

const wf2DefaultLimitText = "The tool loop stopped because it reached the default stopWhen condition, IsStepCount(20)."

// wf2LimitRun runs generate() with the weather tool and returns the step count
// and the default-limit warnings logged.
func wf2LimitRun(t *testing.T, steps [][]provider.StreamChunk, agent func(*WorkflowAgent), call func(*WorkflowGenerateOptions)) (int, []string) {
	t.Helper()
	logged := portcarrywfCaptureWarnings(t)
	cfg := WorkflowAgent{Model: portcarrywfModel(steps...), Tools: []types.Tool{portcarrywfWeatherTool(nil)}}
	if agent != nil {
		agent(&cfg)
	}
	w, err := NewWorkflowAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	opts := WorkflowGenerateOptions{Prompt: "Keep calling the weather tool."}
	if call != nil {
		call(&opts)
	}
	res, err := w.GenerateWithOptions(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return len(res.Steps), portcarrywfDefaultLimitWarnings(logged())
}

func wf2WantLimit(t *testing.T, steps int, warns []string, wantSteps, wantWarns int) {
	t.Helper()
	if steps != wantSteps {
		t.Fatalf("steps = %d, want %d", steps, wantSteps)
	}
	if len(warns) != wantWarns {
		t.Fatalf("default-limit warnings = %q, want %d", warns, wantWarns)
	}
	if wantWarns == 1 && !strings.Contains(warns[0], wf2DefaultLimitText) {
		t.Fatalf("warning = %q, want it to contain %q", warns[0], wf2DefaultLimitText)
	}
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.test.ts :: default step limit warning > warns once when both agents stop at the default limit
func TestTSPortWf2DefaultLimitWarnsOnce(t *testing.T) {
	steps, warns := wf2LimitRun(t, portcarrywfAlwaysToolCalls(25), nil, nil)
	wf2WantLimit(t, steps, warns, 20, 1)
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.test.ts :: default step limit warning > does not warn when the model finishes naturally on step 20
func TestTSPortWf2DefaultLimitNaturalFinishOnStep20(t *testing.T) {
	steps, warns := wf2LimitRun(t, append(portcarrywfAlwaysToolCalls(19), portcarrywfTextStep("Done.")), nil, nil)
	wf2WantLimit(t, steps, warns, 20, 0)
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.test.ts :: default step limit warning > does not warn when step 20 has only a provider-executed tool call
func TestTSPortWf2DefaultLimitProviderExecutedCallOnStep20(t *testing.T) {
	providerStep := portcarrywfToolStep(
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "provider-call", ToolName: "weather", Arguments: map[string]interface{}{"city": "London"}, ProviderExecuted: true}},
		provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "provider-call", ToolName: "weather", Result: map[string]interface{}{"temperature": 18}, ProviderExecuted: true}},
	)
	steps, warns := wf2LimitRun(t, append(portcarrywfAlwaysToolCalls(19), providerStep), nil, nil)
	wf2WantLimit(t, steps, warns, 20, 0)
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.test.ts :: default step limit warning > does not warn for an explicit default limit in the constructor
func TestTSPortWf2DefaultLimitExplicitInConstructor(t *testing.T) {
	steps, warns := wf2LimitRun(t, portcarrywfAlwaysToolCalls(25), func(w *WorkflowAgent) { w.StopWhen = []ai.StopCondition{ai.IsStepCount(20)} }, nil)
	wf2WantLimit(t, steps, warns, 20, 0)
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.test.ts :: default step limit warning > does not warn for an explicit default limit on the call
func TestTSPortWf2DefaultLimitExplicitOnCall(t *testing.T) {
	steps, warns := wf2LimitRun(t, portcarrywfAlwaysToolCalls(25), nil, func(o *WorkflowGenerateOptions) { o.StopWhen = []ai.StopCondition{ai.IsStepCount(20)} })
	wf2WantLimit(t, steps, warns, 20, 0)
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.test.ts :: default step limit warning > does not warn when prepareCall provides a stop condition
func TestTSPortWf2DefaultLimitPrepareCallProvidesStop(t *testing.T) {
	steps, warns := wf2LimitRun(t, portcarrywfAlwaysToolCalls(25), func(w *WorkflowAgent) {
		w.PrepareCall = func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			o.StopWhen = []ai.StopCondition{ai.IsStepCount(20)}
			return o, nil
		}
	}, nil)
	wf2WantLimit(t, steps, warns, 20, 0)
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.test.ts :: default step limit warning > warns when prepareCall returns the default stop condition it received
func TestTSPortWf2DefaultLimitPrepareCallReturnsReceivedDefault(t *testing.T) {
	steps, warns := wf2LimitRun(t, portcarrywfAlwaysToolCalls(25), func(w *WorkflowAgent) {
		w.PrepareCall = func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			return LanguageModelCallOptions{StopWhen: o.StopWhen}, nil
		}
	}, nil)
	wf2WantLimit(t, steps, warns, 20, 1)
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.test.ts :: default step limit warning > does not warn when stream sets an explicit limit
func TestTSPortWf2DefaultLimitStreamExplicitLimit(t *testing.T) {
	logged := portcarrywfCaptureWarnings(t)
	w, err := NewWorkflowAgent(WorkflowAgent{Model: portcarrywfModel(portcarrywfAlwaysToolCalls(25)...), Tools: []types.Tool{portcarrywfWeatherTool(nil)}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := w.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "Keep calling the weather tool.", StopWhen: []ai.StopCondition{ai.IsStepCount(25)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.ReadAll(); err != nil {
		t.Fatal(err)
	}
	wf2WantLimit(t, len(res.Steps()), portcarrywfDefaultLimitWarnings(logged()), 25, 0)
}

// TS: packages/workflow/src/workflow-agent-default-step-limit.integration.test.ts :: stops generate() at the default step limit inside a workflow
//
// The TS test starts a durable workflow run and checks the step count it
// returns (20). Go has no durable run; the same generate() call runs in
// process and returns 20 steps.
func TestTSPortWf2DefaultLimitGenerateReturns20Steps(t *testing.T) {
	steps, _ := wf2LimitRun(t, portcarrywfAlwaysToolCalls(25), nil, nil)
	if steps != 20 {
		t.Fatalf("steps = %d, want 20", steps)
	}
}
