package workflow

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of packages/workflow/src/workflow-execution-result.test.ts. TS tests
// resolveWorkflowStreamResult, which turns an execution outcome into the
// stream() result or a rejection. Go has no such function; the same four
// outcome kinds are asserted on StreamWithOptions and the result it returns.

func wf2StreamOutcome(t *testing.T, ctx context.Context, cfg WorkflowAgent) (*WorkflowStreamResult, error, error) {
	t.Helper()
	a, err := NewWorkflowAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "hello"})
	if err != nil {
		return nil, err, nil
	}
	_, readErr := res.ReadAll()
	return res, nil, readErr
}

// TS: packages/workflow/src/workflow-execution-result.test.ts :: stream interpretation of execution outcomes > returns data for a %s outcome without an exception
//
// completed: the call returns its result and no error. aborted: a call
// cancelled while the model streams still returns its result (the abort is
// data); the call context's cause is on the result, not thrown by the call.
func TestTSPortWf2ExecutionResultReturnsDataWithoutException(t *testing.T) {
	t.Run("completed", func(t *testing.T) {
		res, callErr, readErr := wf2StreamOutcome(t, context.Background(), WorkflowAgent{Model: &wf2Model{steps: [][]provider.StreamChunk{wf2Answer("ok")}}})
		if callErr != nil || readErr != nil || res == nil || res.Err() != nil {
			t.Fatalf("call error %v, read error %v, result error %v; want a result without errors", callErr, readErr, resErr(res))
		}
	})
	t.Run("aborted", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), wf2ConcWatchdog)
		defer cancel()
		cctx, cancelRun := context.WithCancel(ctx)
		defer cancelRun()
		m := &wf2CtxModel{block: make(chan struct{}), reached: make(chan struct{})}
		type out struct {
			res     *WorkflowStreamResult
			callErr error
		}
		done := make(chan out, 1)
		go func() {
			a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
			if err != nil {
				done <- out{nil, err}
				return
			}
			res, err := a.StreamWithOptions(cctx, WorkflowStreamOptions{Prompt: "hello"})
			if err == nil {
				_, _ = res.ReadAll()
			}
			done <- out{res, err}
		}()
		select {
		case <-m.reached:
		case <-ctx.Done():
			t.Fatal("watchdog: the model call never started")
		}
		cancelRun()
		select {
		case o := <-done:
			if o.callErr != nil {
				t.Fatalf("StreamWithOptions error = %v, want the abort returned as data (no exception)", o.callErr)
			}
			if o.res == nil || !errors.Is(o.res.Err(), context.Canceled) {
				t.Fatalf("result error = %v, want context.Canceled on the result", resErr(o.res))
			}
		case <-ctx.Done():
			t.Fatal("watchdog: the call did not end after the cancel")
		}
	})
}

func resErr(r *WorkflowStreamResult) error {
	if r == nil {
		return errors.New("<nil result>")
	}
	return r.Err()
}

// TS: packages/workflow/src/workflow-execution-result.test.ts :: stream interpretation of execution outcomes > preserves a model stream failure as an own error property: %s
//
// TS also tries undefined and false error values, which only JS can throw. A
// model failure is kept on the result (Err) and the call itself does not
// reject.
func TestTSPortWf2ExecutionResultKeepsModelStreamFailure(t *testing.T) {
	boom := errors.New("model failure")
	res, callErr, _ := wf2StreamOutcome(t, context.Background(), WorkflowAgent{Model: &wf2FailingModel{err: boom}})
	if callErr != nil {
		t.Fatalf("StreamWithOptions error = %v, want the model failure on the result instead", callErr)
	}
	if !errors.Is(res.Err(), boom) {
		t.Fatalf("result error = %v, want %v", res.Err(), boom)
	}
}

// TS: packages/workflow/src/workflow-execution-result.test.ts :: stream interpretation of execution outcomes > rejects an execution failure even when its value is undefined: %s
//
// A Go failure always has a value, so only the non-undefined case applies: an
// execution failure (a PrepareCall that fails) is returned by the call itself,
// as the same error value.
func TestTSPortWf2ExecutionResultRejectsExecutionFailure(t *testing.T) {
	failure := errors.New("execution failure")
	_, callErr, _ := wf2StreamOutcome(t, context.Background(), WorkflowAgent{
		Model: &wf2Model{steps: [][]provider.StreamChunk{wf2Answer("ok")}},
		PrepareCall: func(context.Context, LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			return LanguageModelCallOptions{}, failure
		},
	})
	if !errors.Is(callErr, failure) {
		t.Fatalf("StreamWithOptions error = %v, want %v", callErr, failure)
	}
}

// TS: packages/workflow/src/workflow-execution-result.test.ts :: stream interpretation of execution outcomes > preserves a thrown abort separately from an abort returned as data
//
// An abort that stops the call before it starts is the call's error, the
// context's cause itself (the "aborted" case above returns data instead).
func TestTSPortWf2ExecutionResultThrownAbortKeepsCause(t *testing.T) {
	cause := errors.New("cancelled")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	_, callErr, _ := wf2StreamOutcome(t, ctx, WorkflowAgent{Model: &wf2Model{steps: [][]provider.StreamChunk{wf2Answer("unused")}}})
	if !errors.Is(callErr, cause) {
		t.Fatalf("StreamWithOptions error = %v, want the abort cause %v", callErr, cause)
	}
}
