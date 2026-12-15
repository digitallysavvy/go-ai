package ai

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// tsPortCore1CtxModel records the context each doStream call receives. Go's
// abort signal is the call's context: a TS "signal defined / undefined" check
// is whether the context carries a deadline, and "aborted" is ctx.Err().
func tsPortCore1CtxModel(mu *sync.Mutex, ctxs *[]context.Context, steps ...[]provider.StreamChunk) *testutil.MockLanguageModel {
	n := 0
	return &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		defer mu.Unlock()
		*ctxs = append(*ctxs, ctx)
		i := n
		n++
		if i >= len(steps) {
			i = len(steps) - 1
		}
		return testutil.NewMockTextStream(steps[i]), nil
	}}
}

func tsPortCore1HelloStep() []provider.StreamChunk {
	return append(r87cstreambText("1", "Hello"), r87cstreambFinish(types.FinishReasonStop, "stop"))
}

func TestTSPortCore1_StreamTimeoutSignalForwarding(t *testing.T) {
	ms := func(d int) *time.Duration { v := time.Duration(d) * time.Millisecond; return &v }
	for _, tc := range []struct {
		name         string
		timeout      *TimeoutConfig
		callerCancel bool
		wantDeadline bool
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should forward timeout as abort signal to model
		{"timeout as total", &TimeoutConfig{Total: ms(5000)}, false, true},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should merge timeout with abort signal
		{"timeout merged with caller context", &TimeoutConfig{Total: ms(5000)}, true, true},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should pass undefined when no timeout or abortSignal provided
		{"no timeout, no context deadline", nil, false, false},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should merge timeout object with abort signal
		{"timeout object merged with caller context", &TimeoutConfig{Total: ms(5000)}, true, true},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should pass undefined when timeout object has no totalMs
		{"empty timeout object", &TimeoutConfig{}, false, false},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should support both totalMs and stepMs together
		{"totalMs and stepMs", &TimeoutConfig{Total: ms(10000), PerStep: ms(5000)}, false, true},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should forward chunkMs as abort signal to model
		{"chunkMs only: no deadline, call context not aborted", &TimeoutConfig{PerChunk: ms(5000)}, false, false},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should support chunkMs alongside totalMs and stepMs
		{"totalMs, stepMs and chunkMs", &TimeoutConfig{Total: ms(30000), PerStep: ms(10000), PerChunk: ms(5000)}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var ctxs []context.Context
			caller, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := context.Background()
			if tc.callerCancel {
				ctx = caller
			}
			r, err := StreamText(ctx, StreamTextOptions{Model: tsPortCore1CtxModel(&mu, &ctxs, tsPortCore1HelloStep()), Prompt: "test-input", Timeout: tc.timeout, OnError: func(context.Context, error) {}})
			if err != nil {
				t.Fatal(err)
			}
			if err := r.ConsumeStream(); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(ctxs) != 1 {
				t.Fatalf("doStream calls = %d", len(ctxs))
			}
			_, hasDeadline := ctxs[0].Deadline()
			if hasDeadline != tc.wantDeadline {
				t.Fatalf("doStream context has deadline = %v, want %v", hasDeadline, tc.wantDeadline)
			}
			if tc.callerCancel && ctxs[0] == caller {
				t.Fatal("doStream got the caller's own context, not a merged one")
			}
			if tc.callerCancel {
				cancel()
				select {
				case <-ctxs[0].Done():
				case <-time.After(time.Second):
					t.Fatal("cancelling the caller's context did not cancel the doStream context")
				}
			}
		})
	}
}

// Go idiom: each step's call context is derived separately, so the TS identity
// check (toBe) cannot apply; both steps get a context with a deadline, and no
// stale step timer fires after normal completion.
func TestTSPortCore1_StreamStepTimeoutMultiStep(t *testing.T) {
	run := func(t *testing.T, step time.Duration, wait time.Duration) []context.Context {
		t.Helper()
		var mu sync.Mutex
		var ctxs []context.Context
		model := tsPortCore1CtxModel(&mu, &ctxs,
			[]provider.StreamChunk{r87cstreambCall("call-1", "tool1", `{ "value": "test" }`), r87cstreambFinish(types.FinishReasonToolCalls, "tool-calls")},
			append(r87cstreambText("1", "Final response"), r87cstreambFinish(types.FinishReasonStop, "stop")))
		r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "test-input", Tools: []types.Tool{tsPortCore1Tool1()},
			Timeout: &TimeoutConfig{PerStep: &step}, StopWhen: []StopCondition{IsStepCount(2)}, OnError: func(context.Context, error) {}})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.ConsumeStream(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(wait)
		mu.Lock()
		defer mu.Unlock()
		return append([]context.Context(nil), ctxs...)
	}
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should reuse the same abort signal for all steps when stepMs is set
	t.Run("should reuse the same abort signal for all steps when stepMs is set", func(t *testing.T) {
		ctxs := run(t, 5000*time.Millisecond, 0)
		if len(ctxs) != 2 {
			t.Fatalf("doStream calls = %d, want 2", len(ctxs))
		}
		for i, c := range ctxs {
			if _, ok := c.Deadline(); !ok {
				t.Errorf("step %d context has no deadline", i)
			}
		}
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should clear the step timeout on normal completion of a multi-step run
	t.Run("should clear the step timeout on normal completion of a multi-step run", func(t *testing.T) {
		step := 50 * time.Millisecond
		ctxs := run(t, step, 3*step)
		if len(ctxs) != 2 {
			t.Fatalf("doStream calls = %d, want 2", len(ctxs))
		}
		for i, c := range ctxs {
			if errors.Is(c.Err(), context.DeadlineExceeded) || errors.Is(context.Cause(c), context.DeadlineExceeded) {
				t.Errorf("step %d context hit its deadline after normal completion: %v", i, context.Cause(c))
			}
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.timeout > should abort when step timeout expires
func TestTSPortCore1_StreamStepTimeoutAbortsModelCall(t *testing.T) {
	step := 50 * time.Millisecond
	got := make(chan context.Context, 1)
	release := make(chan struct{})
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
		got <- ctx
		return &r87cstreamStallStream{first: nil, rest: tsPortCore1HelloStep(), release: release}, nil
	}}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "test-input", Timeout: &TimeoutConfig{PerStep: &step}, OnError: func(context.Context, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = r.ConsumeStream(); close(done) }()
	c := <-got
	select {
	case <-c.Done():
	case <-time.After(30 * time.Second): // hang net: the step timeout is 50 ms
		t.Fatal("the step timeout did not abort the model call")
	}
	close(release)
	<-done
	var te *TimeoutError
	if !errors.As(context.Cause(c), &te) || te.Reason != TimeoutReasonStep {
		t.Fatalf("doStream context cause = %v (%T), want a step TimeoutError", context.Cause(c), context.Cause(c))
	}
}
