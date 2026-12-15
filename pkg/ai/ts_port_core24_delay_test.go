package ai

import (
	"context"
	"errors"
	"math"
	"runtime"
	"sync"
	"testing"
	"time"
)

// The Go counterpart of provider-utils delay() in pkg/ai is defaultVideoPollDelay
// (the wait between video polls). Fake timers do not exist in Go; these tests use
// short real delays with a watchdog on every wait. Idiom differences: ctx replaces
// AbortSignal; the error is ctx.Err() (context.Canceled / DeadlineExceeded)
// instead of a "Delay was aborted" DOMException.

// core24Delay runs defaultVideoPollDelay in a goroutine and returns a channel
// that receives its result.
func core24Delay(ctx context.Context, d time.Duration) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- defaultVideoPollDelay(ctx, d) }()
	return ch
}

func core24Await(t *testing.T, ch <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("watchdog: %s did not return", what)
		return nil
	}
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > basic delay functionality > should resolve after the specified delay
func TestTSPortCore24DelayResolvesAfterDelay(t *testing.T) {
	const d = 400 * time.Millisecond
	start := time.Now()
	ch := core24Delay(context.Background(), d)
	select {
	case err := <-ch:
		t.Fatalf("returned %v after %v, before the delay of %v", err, time.Since(start), d)
	case <-time.After(d / 4):
	}
	if err := core24Await(t, ch, "delay"); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if el := time.Since(start); el < d {
		t.Fatalf("returned after %v, want at least %v", el, d)
	}
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > basic delay functionality > should resolve immediately when delayInMs is 0
func TestTSPortCore24DelayZeroResolvesImmediately(t *testing.T) {
	if err := core24Await(t, core24Delay(context.Background(), 0), "zero delay"); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > edge cases > should handle negative delays (treated as 0)
func TestTSPortCore24DelayNegativeTreatedAsZero(t *testing.T) {
	if err := core24Await(t, core24Delay(context.Background(), -100*time.Millisecond), "negative delay"); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > abort signal functionality > should reject immediately if signal is already aborted
// Not made: expect(vi.getTimerCount()).toBe(0) (no timer observable in Go); a 1h delay returning promptly shows no wait.
func TestTSPortCore24DelayAlreadyAbortedRejectsImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := core24Await(t, core24Delay(ctx, time.Hour), "delay with a cancelled context")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > abort signal functionality > should reject when signal is aborted during delay
// Go idiom: the abort reason is the context error (TS rejects with its own "Delay was aborted").
func TestTSPortCore24DelayAbortedDuringDelayRejects(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := core24Delay(ctx, time.Hour)
		time.Sleep(50 * time.Millisecond)
		select {
		case err := <-ch:
			t.Fatalf("returned %v before the abort", err)
		default:
		}
		cancel()
		if err := core24Await(t, ch, "aborted delay"); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if err := core24Await(t, core24Delay(ctx, time.Hour), "delay past its deadline"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
	})
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > abort signal functionality > should clean up timeout when aborted
// Not made: vi.getTimerCount() (the timer is stopped by defer timer.Stop(), not observable); asserted instead
// that aborting many 1h delays returns each and leaves no goroutine behind.
func TestTSPortCore24DelayAbortLeavesNothingRunning(t *testing.T) {
	before := runtime.NumGoroutine()
	var wg sync.WaitGroup
	for range 50 {
		ctx, cancel := context.WithCancel(context.Background())
		wg.Add(1)
		go func() { defer wg.Done(); _ = defaultVideoPollDelay(ctx, time.Hour) }()
		cancel()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("watchdog: aborted delays did not return")
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines after = %d, before = %d", after, before)
	}
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > abort signal functionality > should work without signal option
func TestTSPortCore24DelayWithoutSignal(t *testing.T) {
	if err := core24Await(t, core24Delay(context.Background(), 30*time.Millisecond), "delay without a signal"); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > edge cases > should handle very large delays
// Go input: math.MaxInt64 nanoseconds (about 292 years), the largest time.Duration; TS uses Number.MAX_SAFE_INTEGER ms.
// Not made: "resolves after advancing fake time" (cannot advance real time); asserted: still waiting after 100ms,
// and it ends with the abort.
func TestTSPortCore24DelayVeryLargeDelayStillWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := core24Delay(ctx, time.Duration(math.MaxInt64))
	select {
	case err := <-ch:
		t.Fatalf("returned %v, want it still waiting", err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	if err := core24Await(t, ch, "very large delay after abort"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// TS: packages/provider-utils/src/delay.test.ts :: delay > edge cases > should handle multiple delays simultaneously
// Real delays of 100, 200 and 300 ms: each returns not before its own delay, in that order.
func TestTSPortCore24DelayMultipleSimultaneously(t *testing.T) {
	delays := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 300 * time.Millisecond}
	start := time.Now()
	type res struct {
		i  int
		at time.Duration
	}
	out := make(chan res, 3)
	for i, d := range delays {
		go func() {
			_ = defaultVideoPollDelay(context.Background(), d)
			out <- res{i, time.Since(start)}
		}()
	}
	for want := range delays {
		select {
		case r := <-out:
			if r.i != want {
				t.Fatalf("delay %d resolved at position %d, want order 0,1,2", r.i, want)
			}
			if r.at < delays[r.i] {
				t.Fatalf("delay %d resolved after %v, before its %v", r.i, r.at, delays[r.i])
			}
		case <-time.After(10 * time.Second):
			t.Fatal("watchdog: delays did not all resolve")
		}
	}
}
