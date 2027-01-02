package workflow

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func wfRestLast(t *testing.T, st *WorkflowStreamResult, n int, want string) {
	t.Helper()
	if steps := st.Steps(); len(steps) != n || steps[n-1].Text != want {
		t.Fatalf("steps = %+v, want %d ending in %q", steps, n, want)
	}
}

func wfRestBasic(t *testing.T, w *wsWritable) *WorkflowStreamResult {
	t.Helper()
	return wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf2Answer("Echo: hello world")), Instructions: "You are a helpful assistant."}, WorkflowStreamOptions{Messages: r69UserMessages("hello world"), Writable: w})
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > basic text response
func TestTSPortWfRestBasic(t *testing.T) {
	wfRestLast(t, wfRestBasic(t, &wsWritable{}), 1, "Echo: hello world")
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > tags the stream parts of a model step and names the execution it continued with
func TestTSPortWfRestCommitAttempt(t *testing.T) {
	w := &wsWritable{}
	wfRestBasic(t, w)
	parts, _ := w.snapshot()
	if len(parts) < 3 || parts[0].Type != ChunkTypeResetStep || parts[0].AttemptID == "" {
		t.Fatalf("missing initial reset: %+v", parts)
	}
	id := parts[0].AttemptID
	for i, p := range parts {
		if p.CommitAttemptID != "" {
			if i < 2 || p.CommitAttemptID != id {
				t.Fatalf("commit at %d for %q, want %q after model output", i, p.CommitAttemptID, id)
			}
			return
		}
		if p.AttemptID != id {
			t.Fatalf("part %d attempt = %q, want %q", i, p.AttemptID, id)
		}
	}
	t.Fatal("no commit")
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > retries model calls within one durable step attempt
func TestTSPortWfRestRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var starts atomic.Int32
		m := &dsFailing{err: func(n int) (provider.TextStream, error) {
			if n <= 2 {
				e := dsAPICallError(500, map[string]string{"retry-after-ms": "0"})
				e.Message = fmt.Sprintf("model call failed on attempt %d", n)
				return nil, e
			}
			return testutil.NewMockTextStream(wf2Answer(fmt.Sprintf("model-attempts=%d;step-attempt=%d", n, starts.Load()))), nil
		}}
		st := wf2MustRun(t, WorkflowAgent{Model: m, MaxRetries: wf2Int(2), OnStepStart: func(context.Context, ai.OnStepStartEvent) { starts.Add(1) }}, WorkflowStreamOptions{Messages: r69UserMessages("retry the model call")})
		wfRestLast(t, st, 1, "model-attempts=3;step-attempt=1")
		if m.calls() != 3 || starts.Load() != 1 {
			t.Fatalf("model calls = %d, step starts = %d", m.calls(), starts.Load())
		}
	})
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > calls the model once and rejects with its error when the model call fails
func TestTSPortWfRestFailure(t *testing.T) {
	var starts atomic.Int32
	m := &dsFailing{err: func(n int) (provider.TextStream, error) {
		e := dsAPICallError(400, nil)
		e.Message = fmt.Sprintf("model call rejected (call %d, step attempt %d)", n, starts.Load())
		return nil, e
	}}
	st, err := wf2Run(t, WorkflowAgent{Model: m, OnStepStart: func(context.Context, ai.OnStepStartEvent) { starts.Add(1) }}, WorkflowStreamOptions{Messages: r69UserMessages("fail the model call")})
	if err == nil {
		err = st.Err()
	}
	var e *providererrors.ProviderError
	if !errors.As(err, &e) || e.Message != "model call rejected (call 1, step attempt 1)" || m.calls() != 1 {
		t.Fatalf("error = %v, calls = %d", err, m.calls())
	}
}

// Go requires an error even when the provider returns structured error data.
type wfRestTerminal struct{ Type, Code string }

func (e *wfRestTerminal) Error() string { return e.Code }

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > surfaces stream error data without retrying the model step
func TestTSPortWfRestStreamError(t *testing.T) {
	terminal := &wfRestTerminal{"credential", "safe-terminal-classification"}
	m := wf3Model([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, {Type: provider.ChunkTypeError, Err: terminal}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonError, Usage: dsUsage(5, 10)}})
	var mu sync.Mutex
	var seen []error
	w := &wsWritable{}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Writable: w, Messages: r69UserMessages("trigger the terminal error"), OnError: func(_ context.Context, e error) { mu.Lock(); defer mu.Unlock(); seen = append(seen, e) }})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(m.callOpts()) != 1 || len(st.Steps()) != 1 || st.Err() != terminal || st.FinishReason() != types.FinishReasonError || !reflect.DeepEqual(seen, []error{terminal}) {
		t.Fatalf("calls=%d steps=%d err=%v reason=%v callbacks=%v", len(m.callOpts()), len(st.Steps()), st.Err(), st.FinishReason(), seen)
	}
	parts, _ := w.snapshot()
	var n int
	for _, p := range parts {
		if p.Type == provider.ChunkTypeError {
			n++
			if p.Err != terminal || p.AttemptID == "" {
				t.Fatalf("error part = %+v", p)
			}
		}
	}
	if n != 1 {
		t.Fatalf("error parts = %d, want 1", n)
	}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > instructions > string instructions are passed to the model
func TestTSPortWfRestInstructions(t *testing.T) {
	m := wf3Model(wf2Answer("ok"))
	st := wf2MustRun(t, WorkflowAgent{Model: m, Instructions: "You are a pirate."}, WorkflowStreamOptions{Messages: r69UserMessages("ahoy")})
	wfRestLast(t, st, 1, "ok")
	if got := wf3PromptOf(t, m); !reflect.DeepEqual(got, []string{"system:You are a pirate.", "user:ahoy"}) {
		t.Fatalf("prompt = %v", got)
	}
}

// The Go run has no workflow sleep registry to inspect after completion (pkg/workflow/workflow_agent.go:3548).
func TestTSPortWfRestTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		total := 30 * time.Second
		start := time.Now()
		st := wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf2Answer("fast response"))}, WorkflowStreamOptions{Messages: r69UserMessages("test"), Timeout: &ai.TimeoutConfig{Total: &total}})
		wfRestLast(t, st, 1, "fast response")
		synctest.Wait()
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("fast response took %v of virtual time", elapsed)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > prepareCall (GAP) > completes but prepareCall is not applied (GAP)
func TestTSPortWfRestPrepareCall(t *testing.T) {
	st := wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf2Answer("ok")), PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		o.ProviderOptions = map[string]any{"test": map[string]any{"value": nil}}
		return o, nil
	}}, WorkflowStreamOptions{Messages: r69UserMessages("test")})
	if len(st.Steps()) != 1 {
		t.Fatalf("step count = %d", len(st.Steps()))
	}
}
