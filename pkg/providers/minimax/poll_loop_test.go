package minimax

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// minimaxPollServer serves the create call and answers every status poll
// through respond, counting the polls.
func minimaxPollServer(t *testing.T, respond func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var polls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/video_generation", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"task_id": "task-123"}`)
	})
	mux.HandleFunc("/v2/query/video_generation/task-123", func(w http.ResponseWriter, r *http.Request) {
		polls.Add(1)
		respond(w, r)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s, &polls
}

func minimaxWatchdogCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// The interleaving behind the TestTSWire flake of "should throw when polling
// exceeds pollTimeoutMs": the poll deadline fired while a status request was
// in flight and cancelled it, so under load the first poll never reached the
// server. TS checks the deadline only between polls (after each delay) and
// never aborts a status request because of it: a status answer that arrives
// after the deadline is still used. The status reply here is held well past
// the 30 ms poll timeout (the server is slow, nothing waits on it).
func TestDoGenerateStatusRequestInFlightAtPollDeadlineIsNotCancelled(t *testing.T) {
	var cancelled atomic.Bool
	server, polls := minimaxPollServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			cancelled.Store(true)
			return
		case <-time.After(300 * time.Millisecond):
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintln(w, minimaxSucceededResponse())
	})
	model := newVideoModel(providerForMinimaxServer(server.URL), ModelH3)
	opts := minimaxDefaultCallOptions(minimaxProviderOptions(map[string]interface{}{"pollIntervalMs": 10, "pollTimeoutMs": 30}))
	result, err := model.DoGenerate(minimaxWatchdogCtx(t), opts)
	if err != nil {
		t.Fatalf("DoGenerate() = %v (status request cancelled: %v); want the video the late status answer carries", err, cancelled.Load())
	}
	if len(result.Videos) != 1 || polls.Load() != 1 || cancelled.Load() {
		t.Fatalf("videos = %d, polls = %d, cancelled = %v; want 1, 1, false", len(result.Videos), polls.Load(), cancelled.Load())
	}
}

// minimaxVirtualClock replaces the poll loop's clock and delay: each delay
// returns at once and advances the clock by its duration, or by
// firstDelay for the first one (a late timer).
type minimaxVirtualClock struct {
	now        time.Time
	delays     int
	firstDelay time.Duration
}

func (c *minimaxVirtualClock) install(m *VideoModel) {
	m.now = func() time.Time { return c.now }
	m.sleep = func(ctx context.Context, d time.Duration) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.delays++
		if c.delays == 1 && c.firstDelay > 0 {
			d = c.firstDelay
		}
		c.now = c.now.Add(d)
		return nil
	}
}

// TS polling > should throw when polling exceeds pollTimeoutMs, with the
// recorded options (pollIntervalMs 10, pollTimeoutMs 30) on a virtual clock:
// TS delays, then throws when Date.now() - startTime > pollTimeoutMs, else
// polls. Polls run at 10, 20 and 30 ms (30 is not > 30) and the check at 40
// throws, without depending on the machine's load.
func TestDoGenerateTimeoutOnVirtualClock(t *testing.T) {
	server, polls := minimaxPollServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintln(w, `{"task":{"id":"task-123","status":"running"}}`)
	})
	model := newVideoModel(providerForMinimaxServer(server.URL), ModelH3)
	clock := &minimaxVirtualClock{now: time.Unix(1700000000, 0)}
	clock.install(model)
	opts := minimaxDefaultCallOptions(minimaxProviderOptions(map[string]interface{}{"pollIntervalMs": 10, "pollTimeoutMs": 30}))
	_, err := model.DoGenerate(minimaxWatchdogCtx(t), opts)
	mmErr, ok := err.(*Error)
	if !ok || mmErr.Name != "MINIMAX_VIDEO_GENERATION_TIMEOUT" || mmErr.Message != "MiniMax video generation timed out after 30ms. Task ID: task-123" {
		t.Fatalf("err = %v (%T), want MINIMAX_VIDEO_GENERATION_TIMEOUT for task-123 after 30ms", err, err)
	}
	if polls.Load() != 3 || clock.delays != 4 {
		t.Fatalf("polls = %d, delays = %d; want 3 and 4", polls.Load(), clock.delays)
	}

	t.Run("a first delay that ends past the timeout throws before any poll", func(t *testing.T) {
		server, polls := minimaxPollServer(t, func(w http.ResponseWriter, r *http.Request) {
			t.Error("status polled after the deadline had passed")
		})
		model := newVideoModel(providerForMinimaxServer(server.URL), ModelH3)
		clock := &minimaxVirtualClock{now: time.Unix(1700000000, 0), firstDelay: 31 * time.Millisecond}
		clock.install(model)
		_, err := model.DoGenerate(minimaxWatchdogCtx(t), opts)
		if mmErr, ok := err.(*Error); !ok || mmErr.Name != "MINIMAX_VIDEO_GENERATION_TIMEOUT" || polls.Load() != 0 {
			t.Fatalf("err = %v, polls = %d; want the timeout and no poll", err, polls.Load())
		}
	})

	t.Run("a cancelled context during the delay is returned as its cause", func(t *testing.T) {
		server, _ := minimaxPollServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintln(w, `{"task":{"id":"task-123","status":"running"}}`)
		})
		model := newVideoModel(providerForMinimaxServer(server.URL), ModelH3)
		cause := fmt.Errorf("test: caller gave up")
		ctx, cancel := context.WithCancelCause(minimaxWatchdogCtx(t))
		model.now = time.Now
		model.sleep = func(context.Context, time.Duration) error {
			cancel(cause)
			return ctx.Err()
		}
		_, err := model.DoGenerate(ctx, opts)
		if err != cause {
			t.Fatalf("err = %v, want the context's cause", err)
		}
	})
}

// The real delay honours the context.
func TestMinimaxPollDelayHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := minimaxPollDelay(ctx, time.Hour); err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if err := minimaxPollDelay(context.Background(), 0); err != nil {
		t.Fatalf("zero delay: %v", err)
	}
}
