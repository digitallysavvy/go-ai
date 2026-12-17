package ai

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Deterministic repro for the macOS CI failure of
// TestTSPortCore9_RetryGetsFreshFirstChunkBudget/callback: on a virtual clock
// (synctest), the first attempt's error arrives 1 ms before its 50 ms
// first-chunk budget ends and the retry callback then takes 100 ms. If any of
// that time were charged to the retry, its first chunk at 49 ms would time
// out. The retry gets a fresh budget measured from its own open: 49 ms
// succeeds, 51 ms is a first-chunk timeout.
func TestCore7RetryFirstChunkBudgetIsFreshAfterSlowCallback(t *testing.T) {
	for _, tc := range []struct {
		name      string
		retryWait time.Duration
		wantText  string
		wantCause string
	}{
		{"within_budget", 49 * time.Millisecond, "Hello", ""},
		{"past_budget", 51 * time.Millisecond, "", "First chunk timeout of 50ms exceeded"},
	} {
		for _, kind := range []string{"stream", "callback"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					m := &tstoModel{}
					model := m.model(func(n int, ctx context.Context) (provider.TextStream, error) {
						if n == 1 {
							return &tstoStream{ctx: ctx, steps: tstoDelayed(49*time.Millisecond, tstoErrChunk("retryable stream error"))}, nil
						}
						return &tstoStream{ctx: ctx, steps: tstoDelayed(tc.retryWait, tstoTextAll("1", "Hello")...)}, nil
					})
					opts := StreamTextOptions{Model: model, Prompt: "test", Timeout: &TimeoutConfig{FirstChunk: tstoMs(50), PerChunk: tstoMs(50)},
						Internal: tstoInstantRetry()}
					if kind == "stream" {
						opts.StreamRetries = intPtr(1)
						opts.OnError = func(context.Context, error) { time.Sleep(100 * time.Millisecond) }
					} else {
						opts.StreamRetries = intPtr(0)
						opts.OnErrorRetry = func(context.Context, StreamTextOnErrorRetryEvent) bool {
							time.Sleep(100 * time.Millisecond) // a slow callback, on the virtual clock
							return true
						}
					}
					res, _ := tstoRun(t, opts)
					if m.calls() != 2 || tstoCauseMessage(m.ctx(1)) != tc.wantCause || res.Text() != tc.wantText {
						t.Fatalf("calls = %d, cause = %q, text = %q, err = %v", m.calls(), tstoCauseMessage(m.ctx(1)), res.Text(), res.Err())
					}
				})
			})
		}
	}
}
