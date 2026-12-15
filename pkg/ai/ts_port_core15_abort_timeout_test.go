package ai

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Ports of packages/ai/src/util/set-abort-timeout.test.ts and
// merge-abort-signals.test.ts (ai@7.0.187). Go has no AbortController or
// AbortSignal: a call's cancellation is a context.Context and its abort reason
// is context.Cause. Counterparts in this module (searched whole module:
// context.AfterFunc, WithTimeoutCause, WithCancelCause, mergeAbortContext):
//   - setAbortTimeout({abortController, label, timeoutMs}) is the deadline with
//     a TimeoutError cause that TimeoutConfig.CreateTimeoutContext arms
//     (timeout.go, labels "Step", "First chunk", "Chunk");
//   - mergeAbortSignals(abortSignal, timeoutMs) is withOptionalTimeout
//     (batch.go): the caller's context with a total timeout whose cause is the
//     total TimeoutError. A second caller signal has no Go counterpart in
//     pkg/ai or pkg/agent (the only two-context merge helpers are
//     pkg/providers/topaz and heygen mergeAbortContext).
// TS fake timers are real short timers here.

func tsPC15Dur(d time.Duration) *time.Duration { return &d }

func tsPC15WaitDone(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("context did not end")
	}
}

func TestTSPortCore15_SetAbortTimeout(t *testing.T) {
	// TS: packages/ai/src/util/set-abort-timeout.test.ts :: setAbortTimeout > should not abort the controller before the timeout elapses
	t.Run("should not abort the controller before the timeout elapses", func(t *testing.T) {
		tc := &TimeoutConfig{PerStep: tsPC15Dur(2 * time.Second)}
		ctx, cancel := tc.CreateTimeoutContext(context.Background(), "step")
		defer cancel()
		time.Sleep(50 * time.Millisecond)
		if ctx.Err() != nil {
			t.Errorf("context ended before the timeout: %v", ctx.Err())
		}
	})
	// TS: packages/ai/src/util/set-abort-timeout.test.ts :: setAbortTimeout > should abort the controller when the timeout elapses
	t.Run("should abort the controller when the timeout elapses", func(t *testing.T) {
		tc := &TimeoutConfig{PerStep: tsPC15Dur(50 * time.Millisecond)}
		ctx, cancel := tc.CreateTimeoutContext(context.Background(), "step")
		defer cancel()
		tsPC15WaitDone(t, ctx)
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Errorf("ctx.Err() = %v, want DeadlineExceeded", ctx.Err())
		}
	})
	// TS: packages/ai/src/util/set-abort-timeout.test.ts :: setAbortTimeout > should abort with a TimeoutError DOMException
	t.Run("should abort with a TimeoutError DOMException", func(t *testing.T) {
		tc := &TimeoutConfig{PerStep: tsPC15Dur(50 * time.Millisecond)}
		ctx, cancel := tc.CreateTimeoutContext(context.Background(), "step")
		defer cancel()
		tsPC15WaitDone(t, ctx)
		var te *TimeoutError
		if !errors.As(context.Cause(ctx), &te) || te.ErrorName() != "TimeoutError" {
			t.Errorf("cause = %v, want a TimeoutError named TimeoutError", context.Cause(ctx))
		}
	})
	// TS: packages/ai/src/util/set-abort-timeout.test.ts :: setAbortTimeout > should include the label and duration in the abort reason message
	t.Run("should include the label and duration in the abort reason message", func(t *testing.T) {
		tc := &TimeoutConfig{PerChunk: tsPC15Dur(250 * time.Millisecond)}
		ctx, cancel := tc.CreateTimeoutContext(context.Background(), "chunk")
		defer cancel()
		tsPC15WaitDone(t, ctx)
		if got := context.Cause(ctx).Error(); got != "Chunk timeout of 250ms exceeded" {
			t.Errorf("message = %q, want %q", got, "Chunk timeout of 250ms exceeded")
		}
	})
	// TS: packages/ai/src/util/set-abort-timeout.test.ts :: setAbortTimeout > should return a timeout id that can be cleared to cancel the abort
	t.Run("should return a timeout id that can be cleared to cancel the abort", func(t *testing.T) {
		// The timeout id is the returned cancel func. Calling it ends the
		// context itself (Canceled, not the timeout): after the original
		// timeout would have elapsed the cause is still not the TimeoutError.
		tc := &TimeoutConfig{PerStep: tsPC15Dur(50 * time.Millisecond)}
		ctx, cancel := tc.CreateTimeoutContext(context.Background(), "step")
		cancel()
		time.Sleep(100 * time.Millisecond)
		var te *TimeoutError
		if errors.As(context.Cause(ctx), &te) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Errorf("a cleared timeout still aborted with its TimeoutError: %v", context.Cause(ctx))
		}
	})
	// TS: packages/ai/src/util/set-abort-timeout.test.ts :: setAbortTimeout > should return undefined when abortController is undefined
	t.Run("should return undefined when abortController is undefined", func(t *testing.T) {
		// TS: nothing to abort, no timer. Go: no timeout configuration (nil)
		// leaves the context as is.
		var tc *TimeoutConfig
		parent := context.Background()
		ctx, cancel := tc.CreateTimeoutContext(parent, "step")
		defer cancel()
		if ctx != parent {
			t.Errorf("a nil config derived a new context")
		}
	})
	// TS: packages/ai/src/util/set-abort-timeout.test.ts :: setAbortTimeout > should return undefined when timeoutMs is undefined
	t.Run("should return undefined when timeoutMs is undefined", func(t *testing.T) {
		tc := &TimeoutConfig{}
		parent, stop := context.WithCancel(context.Background())
		defer stop()
		ctx, cancel := tc.CreateTimeoutContext(parent, "step")
		defer cancel()
		time.Sleep(50 * time.Millisecond)
		if ctx != parent || ctx.Err() != nil {
			t.Errorf("an unset timeout armed a timer or derived a context (err %v)", ctx.Err())
		}
	})
}

func TestTSPortCore15_MergeAbortSignals(t *testing.T) {
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should return a signal that is initially not aborted
	t.Run("should return a signal that is initially not aborted", func(t *testing.T) {
		parent, stop := context.WithCancel(context.Background())
		defer stop()
		ctx, cancel := withOptionalTimeout(parent, tsPC15Dur(time.Hour))
		defer cancel()
		if ctx.Err() != nil {
			t.Errorf("merged context already ended: %v", ctx.Err())
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should abort when the first signal aborts
	t.Run("should abort when the first signal aborts", func(t *testing.T) {
		parent, stop := context.WithCancel(context.Background())
		ctx, cancel := withOptionalTimeout(parent, tsPC15Dur(time.Hour))
		defer cancel()
		stop()
		if ctx.Err() == nil {
			t.Errorf("merged context did not end when the caller context ended")
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should preserve the abort reason from the triggering signal
	t.Run("should preserve the abort reason from the triggering signal", func(t *testing.T) {
		reason := errors.New("custom abort reason")
		parent, stop := context.WithCancelCause(context.Background())
		ctx, cancel := withOptionalTimeout(parent, tsPC15Dur(time.Hour))
		defer cancel()
		stop(reason)
		if got := context.Cause(ctx); got != reason { //nolint:errorlint // identity, as TS toBe(reason)
			t.Errorf("cause = %v, want the caller's reason", got)
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should preserve string abort reason
	t.Run("should preserve string abort reason", func(t *testing.T) {
		// A Go cause is an error; the string reason becomes errors.New("string reason").
		reason := errors.New("string reason")
		parent, stop := context.WithCancelCause(context.Background())
		ctx, cancel := withOptionalTimeout(parent, tsPC15Dur(time.Hour))
		defer cancel()
		stop(reason)
		if got := context.Cause(ctx); got != reason { //nolint:errorlint // identity
			t.Errorf("cause = %v, want %v", got, reason)
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should handle already-aborted signals
	t.Run("should handle already-aborted signals", func(t *testing.T) {
		reason := errors.New("already aborted")
		parent, stop := context.WithCancelCause(context.Background())
		stop(reason)
		ctx, cancel := withOptionalTimeout(parent, tsPC15Dur(time.Hour))
		defer cancel()
		if ctx.Err() == nil || context.Cause(ctx) != reason { //nolint:errorlint // identity
			t.Errorf("err = %v cause = %v, want ended with the caller's reason", ctx.Err(), context.Cause(ctx))
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should return undefined when no signals provided
	t.Run("should return undefined when no signals provided", func(t *testing.T) {
		// TS returns no signal at all. Go: without a timeout the caller's
		// context comes back unchanged (nothing derived, nothing to cancel).
		parent := context.Background()
		ctx, cancel := withOptionalTimeout(parent, nil)
		defer cancel()
		if ctx != parent {
			t.Errorf("a nil timeout derived a new context")
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should create a timeout signal from numeric input
	t.Run("should create a timeout signal from numeric input", func(t *testing.T) {
		ctx, cancel := withOptionalTimeout(context.Background(), tsPC15Dur(10*time.Millisecond))
		defer cancel()
		if ctx.Err() != nil {
			t.Fatalf("ended immediately: %v", ctx.Err())
		}
		tsPC15WaitDone(t, ctx)
		var te *TimeoutError
		if !errors.As(context.Cause(ctx), &te) || te.ErrorName() != "TimeoutError" {
			t.Errorf("cause = %v, want a TimeoutError", context.Cause(ctx))
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should preserve the first abort reason when mixing signals and timeouts
	t.Run("should preserve the first abort reason when mixing signals and timeouts", func(t *testing.T) {
		reason := errors.New("manual abort reason")
		parent, stop := context.WithCancelCause(context.Background())
		ctx, cancel := withOptionalTimeout(parent, tsPC15Dur(100*time.Millisecond))
		defer cancel()
		stop(reason)
		if ctx.Err() == nil || context.Cause(ctx) != reason { //nolint:errorlint // identity
			t.Errorf("err = %v cause = %v, want the manual reason", ctx.Err(), context.Cause(ctx))
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should return the signal directly when only one valid signal provided
	t.Run("should return the signal directly when only one valid signal provided", func(t *testing.T) {
		parent, stop := context.WithCancel(context.Background())
		defer stop()
		ctx, cancel := withOptionalTimeout(parent, nil)
		defer cancel()
		if ctx != parent {
			t.Errorf("the caller's context was wrapped")
		}
	})
	// TS: packages/ai/src/util/merge-abort-signals.test.ts :: mergeAbortSignals > should return the original signal when only one signal provided
	t.Run("should return the original signal when only one signal provided", func(t *testing.T) {
		parent, stop := context.WithCancel(context.Background())
		defer stop()
		ctx, cancel := withOptionalTimeout(parent, nil)
		defer cancel()
		if ctx != parent {
			t.Errorf("the caller's context was wrapped")
		}
	})
}
