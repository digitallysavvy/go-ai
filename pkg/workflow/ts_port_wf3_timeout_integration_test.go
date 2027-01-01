package workflow

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent-timeout.integration.test.ts.
// TS starts the workflows of test/timeout-workflows.ts in the Workflow
// runtime, with the scenario models of test/timeout-model.ts; the Go agent
// has no separate runtime, so each test runs the same workflow function
// directly in a testing/synctest bubble (the model delays and the timeouts
// follow the bubble clock). The run "completing" is the call returning
// without an error.

// TS: packages/workflow/src/workflow-agent-timeout.integration.test.ts :: WorkflowAgent timeout configuration in the Workflow runtime > ends a stream on a chunk timeout and reports an abort
func TestTSPortWf3TimeoutIntegrationStreamChunkTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The stream-stall scenario: one text delta, then the stream stays open.
		m := wf3tmoModel(wf3tmoConst(wf3tmoHello()), true)
		w, err := NewWorkflowAgent(WorkflowAgent{Model: m})
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var aborts, errs, ends int
		res, err := w.StreamWithOptions(context.Background(), WorkflowStreamOptions{
			Prompt:  "Say hello.",
			Timeout: &ai.TimeoutConfig{PerChunk: wf3tmoDur(300)},
			OnAbort: func(context.Context, []types.StepResult) { mu.Lock(); aborts++; mu.Unlock() },
			OnError: func(context.Context, error) { mu.Lock(); errs++; mu.Unlock() },
			OnEnd:   func(context.Context, ai.OnFinishEvent) { mu.Lock(); ends++; mu.Unlock() },
		})
		if err != nil {
			t.Fatalf("the run did not complete: %v", err)
		}
		wf3tmoWithin(t, "the stream", func() { _, _ = res.ReadAll() })
		mu.Lock()
		defer mu.Unlock()
		if n := len(res.Steps()); n != 0 || aborts != 1 || errs != 0 || ends != 0 {
			t.Fatalf("stepCount/abortCalls/errorCalls/endCalls = %d/%d/%d/%d, want 0/1/0/0", n, aborts, errs, ends)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-timeout.integration.test.ts :: WorkflowAgent timeout configuration in the Workflow runtime > completes two model calls with per-call timeouts
func TestTSPortWf3TimeoutIntegrationTwoModelCallsWithPerCallTimeouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The two-step scenario: each model call takes 100 ms; the first asks for
		// getTemperature, the second (a prompt with a tool message) answers.
		m := wf3tmoDelayed(portcarrywfModel(
			portcarrywfToolStep(portcarrywfCall("temperature-call", "getTemperature", map[string]interface{}{"city": "London"})),
			portcarrywfTextStep("It is 18°C."),
		), 100*time.Millisecond)
		tool := types.Tool{Name: "getTemperature", Description: "t", Parameters: portcarrywfCitySchema(),
			Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
				return map[string]interface{}{"city": in["city"], "temperature": 18}, nil
			}}
		w, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tool}})
		if err != nil {
			t.Fatal(err)
		}
		res, err := w.StreamWithOptions(context.Background(), WorkflowStreamOptions{
			Prompt:  "What is the temperature in London?",
			Timeout: &ai.TimeoutConfig{PerStep: wf3tmoDur(1000), FirstChunk: wf3tmoDur(1000), PerChunk: wf3tmoDur(1000)},
		})
		if err != nil {
			t.Fatal(err)
		}
		wf3tmoWithin(t, "the stream", func() { _, _ = res.ReadAll() })
		steps := res.Steps()
		if len(steps) != 2 || steps[1].Text != "It is 18°C." {
			t.Fatalf("stepCount = %d, last step text = %q, want 2 and It is 18°C.", len(steps), func() string {
				if len(steps) > 0 {
					return steps[len(steps)-1].Text
				}
				return ""
			}())
		}
	})
}

// TS: packages/workflow/src/workflow-agent-timeout.integration.test.ts :: WorkflowAgent timeout configuration in the Workflow runtime > rejects generate with a step timeout
func TestTSPortWf3TimeoutIntegrationGenerateStepTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The generate-stall scenario: doGenerate waits for the abort and reports it.
		w, err := NewWorkflowAgent(WorkflowAgent{Model: portcarrywfHangingGenerateModel()})
		if err != nil {
			t.Fatal(err)
		}
		var gotErr error
		wf3tmoWithin(t, "generate", func() {
			_, gotErr = w.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "Say hello.", Timeout: &ai.TimeoutConfig{PerStep: wf3tmoDur(300)}})
		})
		wf3tmoWantTimeout(t, "generate error", gotErr, "Step timeout of 300ms exceeded")
	})
}
