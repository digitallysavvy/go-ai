package workflow

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/workflow/src/workflow-agent-abort-reason.test.ts (the
// generate cases). The scripted model is TS abortingModel: it aborts the
// caller's context with the reason, then fails with the context's cause.
// TS's default AbortError reason is context.Canceled in Go.

// wf3abCalls records the callbacks of the constructor and of the call.
type wf3abCalls struct {
	mu                                             sync.Mutex
	ctorErrors, callErrors, ctorAborts, callAborts []error
	ctorAbortSteps, callAbortSteps                 [][]types.StepResult
	ctorAbortCount, callAbortCount                 int
}

func (c *wf3abCalls) ctor(model *testutil.MockLanguageModel) WorkflowAgent {
	zero := 0
	return WorkflowAgent{Model: model, MaxRetries: &zero,
		OnError: func(_ context.Context, e error) { c.mu.Lock(); c.ctorErrors = append(c.ctorErrors, e); c.mu.Unlock() },
		OnAbort: func(_ context.Context, steps []types.StepResult) {
			c.mu.Lock()
			c.ctorAbortCount++
			c.ctorAbortSteps = append(c.ctorAbortSteps, steps)
			c.mu.Unlock()
		}}
}

func (c *wf3abCalls) callOpts() WorkflowGenerateOptions {
	return WorkflowGenerateOptions{Prompt: wf3tmoPrompt,
		OnError: func(_ context.Context, e error) { c.mu.Lock(); c.callErrors = append(c.callErrors, e); c.mu.Unlock() },
		OnAbort: func(_ context.Context, steps []types.StepResult) {
			c.mu.Lock()
			c.callAbortCount++
			c.callAbortSteps = append(c.callAbortSteps, steps)
			c.mu.Unlock()
		}}
}

func wf3abGenerate(t *testing.T, calls *wf3abCalls, model *testutil.MockLanguageModel, ctx context.Context) error {
	t.Helper()
	w, err := NewWorkflowAgent(calls.ctor(model))
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.GenerateWithOptions(ctx, calls.callOpts())
	return err
}

// TS: packages/workflow/src/workflow-agent-abort-reason.test.ts :: WorkflowAgent abort reasons > reports a generate() abort with a custom reason as an abort
func TestTSPortWf3AbortReasonGenerateCustomReasonIsAnAbort(t *testing.T) {
	reason := errors.New("user cancelled")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	calls := &wf3abCalls{}
	err := wf3abGenerate(t, calls, portcarrywfAbortingModel(cancel, reason), ctx)
	if err != reason { //nolint:errorlint // TS rejects.toBe(reason): the same error value
		t.Fatalf("err = %v (%T), want the abort reason itself", err, err)
	}
	calls.mu.Lock()
	defer calls.mu.Unlock()
	if len(calls.callErrors) != 0 || len(calls.ctorErrors) != 0 {
		t.Fatalf("onError calls = %v / %v, want none", calls.callErrors, calls.ctorErrors)
	}
	if calls.callAbortCount != 1 || calls.ctorAbortCount != 1 {
		t.Fatalf("onAbort calls = %d (call), %d (constructor), want 1 each", calls.callAbortCount, calls.ctorAbortCount)
	}
	if len(calls.callAbortSteps[0]) != 0 || len(calls.ctorAbortSteps[0]) != 0 {
		t.Fatalf("onAbort steps = %v / %v, want none", calls.callAbortSteps[0], calls.ctorAbortSteps[0])
	}
}

// TS: packages/workflow/src/workflow-agent-abort-reason.test.ts :: WorkflowAgent abort reasons > agrees with ToolLoopAgent for a generate() abort with a custom reason
func TestTSPortWf3AbortReasonGenerateAgreesWithToolLoopAgent(t *testing.T) {
	zero := 0
	var mu sync.Mutex
	var toolLoopErrors, workflowErrors int

	toolLoopReason := errors.New("user cancelled")
	tlCtx, tlCancel := context.WithCancelCause(context.Background())
	defer tlCancel(nil)
	toolLoop := agent.NewToolLoopAgent(agent.AgentConfig{Model: portcarrywfAbortingModel(tlCancel, toolLoopReason), MaxRetries: &zero,
		ErrorHandler: func(context.Context, error) { mu.Lock(); toolLoopErrors++; mu.Unlock() }})
	_, tlErr := toolLoop.Generate(tlCtx, agent.AgentGenerateOptions{Prompt: wf3tmoPrompt})

	workflowReason := errors.New("user cancelled")
	wfCtx, wfCancel := context.WithCancelCause(context.Background())
	defer wfCancel(nil)
	w, err := NewWorkflowAgent(WorkflowAgent{Model: portcarrywfAbortingModel(wfCancel, workflowReason), MaxRetries: &zero,
		OnError: func(context.Context, error) { mu.Lock(); workflowErrors++; mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	_, wfErr := w.GenerateWithOptions(wfCtx, WorkflowGenerateOptions{Prompt: wf3tmoPrompt})

	if tlErr != toolLoopReason { //nolint:errorlint // TS rejects.toBe(reason)
		t.Fatalf("ToolLoopAgent err = %v (%T), want its abort reason itself", tlErr, tlErr)
	}
	if wfErr != workflowReason { //nolint:errorlint // TS rejects.toBe(reason)
		t.Fatalf("WorkflowAgent err = %v (%T), want its abort reason itself", wfErr, wfErr)
	}
	mu.Lock()
	defer mu.Unlock()
	if toolLoopErrors != 0 || workflowErrors != 0 {
		t.Fatalf("onError calls = %d (ToolLoopAgent), %d (WorkflowAgent), want none", toolLoopErrors, workflowErrors)
	}
}

// TS: packages/workflow/src/workflow-agent-abort-reason.test.ts :: WorkflowAgent abort reasons > reports a generate() abort without a reason as an abort
func TestTSPortWf3AbortReasonGenerateWithoutReasonIsAnAbort(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	calls := &wf3abCalls{}
	err := wf3abGenerate(t, calls, portcarrywfAbortingModel(cancel, nil), ctx)
	// TS: the rejection is the default AbortError, the signal's reason.
	if !errors.Is(err, context.Canceled) || context.Cause(ctx) != context.Canceled {
		t.Fatalf("err = %v, signal cause = %v, want context.Canceled (the default abort reason)", err, context.Cause(ctx))
	}
	calls.mu.Lock()
	defer calls.mu.Unlock()
	if len(calls.callErrors) != 0 || len(calls.ctorErrors) != 0 || calls.callAbortCount != 1 || calls.ctorAbortCount != 1 {
		t.Fatalf("onError = %v / %v, onAbort = %d / %d, want no errors and one abort each", calls.callErrors, calls.ctorErrors, calls.callAbortCount, calls.ctorAbortCount)
	}
}

// TS: packages/workflow/src/workflow-agent-abort-reason.test.ts :: WorkflowAgent abort reasons > reports a model error without an abort as a failure
func TestTSPortWf3AbortReasonModelErrorWithoutAbortIsAFailure(t *testing.T) {
	providerErr := errors.New("provider unavailable")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return nil, providerErr
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return nil, providerErr },
	}
	zero := 0
	w, err := NewWorkflowAgent(WorkflowAgent{Model: model, MaxRetries: &zero})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var errs []error
	aborts := 0
	_, err = w.GenerateWithOptions(ctx, WorkflowGenerateOptions{Prompt: wf3tmoPrompt,
		OnError: func(_ context.Context, e error) { mu.Lock(); errs = append(errs, e); mu.Unlock() },
		OnAbort: func(context.Context, []types.StepResult) { mu.Lock(); aborts++; mu.Unlock() }})
	if err != providerErr { //nolint:errorlint // TS rejects.toBe(providerError)
		t.Fatalf("err = %v (%T), want the provider error itself", err, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(errs) != 1 || errs[0] != providerErr || aborts != 0 { //nolint:errorlint // TS toHaveBeenCalledWith({error: providerError})
		t.Fatalf("onError calls = %v, onAbort calls = %d, want one call with the provider error and no abort", errs, aborts)
	}
}
