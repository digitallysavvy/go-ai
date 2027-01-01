package minimax

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// minimaxBoundSeam replaces the per-status-request bound with one the test
// fires: fire cancels the bounded context with the bound's own cause, as the
// 5 minute timer would.
type minimaxBoundSeam struct {
	mu      sync.Mutex
	cancels []context.CancelCauseFunc
}

func (s *minimaxBoundSeam) install(m *VideoModel) {
	m.boundStatus = func(ctx context.Context) (context.Context, context.CancelFunc) {
		bctx, cancel := context.WithCancelCause(ctx)
		s.mu.Lock()
		s.cancels = append(s.cancels, cancel)
		s.mu.Unlock()
		return bctx, func() { cancel(context.Canceled) }
	}
}

func (s *minimaxBoundSeam) fire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.cancels {
		c(errMinimaxStatusBound)
	}
}

func wantMinimaxStatusBoundError(t *testing.T, err error) {
	t.Helper()
	var mmErr *Error
	if !errors.As(err, &mmErr) || mmErr.Name != "MINIMAX_VIDEO_GENERATION_TIMEOUT" ||
		mmErr.Message != "MiniMax status request did not finish within 300000ms. Task ID: task-123" {
		t.Fatalf("err = %v (%T), want MINIMAX_VIDEO_GENERATION_TIMEOUT for the status request bound", err, err)
	}
}

// A status request is bounded by 5 minutes in total (a Go safety bound: TS
// fetch has undici's connect and body timeouts, Go's transport has no body
// timeout). TS's own rule is kept: the poll deadline is checked only between
// polls. The bound cuts a status answer whose body never finishes and a
// server that never finishes the TLS handshake, on a context with no
// deadline, and the result is MiniMax's own timeout error.
func TestMinimaxStatusRequestIsBounded(t *testing.T) {
	t.Run("body never finishes", func(t *testing.T) {
		seam := &minimaxBoundSeam{}
		release := make(chan struct{})
		server, polls := minimaxPollServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"task":`)
			w.(http.Flusher).Flush()
			seam.fire()
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		// Registered after the server's Close, so it runs first and the
		// handler returns before Close waits for it.
		t.Cleanup(func() { close(release) })
		model := newVideoModel(providerForMinimaxServer(server.URL), ModelH3)
		clock := &minimaxVirtualClock{now: time.Unix(1700000000, 0)}
		clock.install(model)
		seam.install(model)
		opts := minimaxDefaultCallOptions(minimaxProviderOptions(map[string]interface{}{"pollIntervalMs": 10, "pollTimeoutMs": 600000}))
		done := make(chan error, 1)
		go func() {
			_, err := model.DoGenerate(context.Background(), opts)
			done <- err
		}()
		select {
		case err := <-done:
			wantMinimaxStatusBoundError(t, err)
		case <-time.After(20 * time.Second):
			t.Fatal("watchdog: DoGenerate did not return after the bound fired")
		}
		if polls.Load() != 1 {
			t.Fatalf("polls = %d, want 1", polls.Load())
		}
	})

	t.Run("TLS handshake never finishes", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		seam := &minimaxBoundSeam{}
		accepted := make(chan net.Conn, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- conn
			seam.fire()
		}()
		t.Cleanup(func() {
			select {
			case c := <-accepted:
				_ = c.Close()
			default:
			}
		})
		model := newVideoModel(providerForMinimaxServer("https://"+ln.Addr().String()), ModelH3)
		seam.install(model)
		done := make(chan error, 1)
		go func() {
			_, err := model.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: []byte(`{"taskId":"task-123"}`)})
			done <- err
		}()
		select {
		case err := <-done:
			wantMinimaxStatusBoundError(t, err)
		case <-time.After(20 * time.Second):
			t.Fatal("watchdog: DoStatus did not return after the bound fired")
		}
	})

	t.Run("the caller's cancel keeps its cause", func(t *testing.T) {
		cause := errors.New("test: caller gave up")
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		server, _ := minimaxPollServer(t, func(w http.ResponseWriter, r *http.Request) {
			cancel(cause)
			<-r.Context().Done()
		})
		model := newVideoModel(providerForMinimaxServer(server.URL), ModelH3)
		clock := &minimaxVirtualClock{now: time.Unix(1700000000, 0)}
		clock.install(model)
		seam := &minimaxBoundSeam{}
		seam.install(model)
		wctx, wcancel := context.WithTimeout(ctx, 20*time.Second)
		defer wcancel()
		_, err := model.DoGenerate(wctx, minimaxDefaultCallOptions(nil))
		if !errors.Is(err, cause) {
			t.Fatalf("err = %v, want the caller's cause", err)
		}
	})
}

// The default bound is 5 minutes from the start of the status request and
// carries the bound's own cause.
func TestMinimaxDefaultStatusBound(t *testing.T) {
	before := time.Now()
	ctx, cancel := minimaxBoundStatus(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok || deadline.Before(before.Add(5*time.Minute)) || deadline.After(time.Now().Add(5*time.Minute)) {
		t.Fatalf("deadline = %v (ok %v), want 5 minutes from now", deadline, ok)
	}
	parent, pcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer pcancel()
	expired, ecancel := minimaxBoundStatus(parent)
	defer ecancel()
	<-expired.Done()
	if errors.Is(context.Cause(expired), errMinimaxStatusBound) {
		t.Fatal("a parent deadline must not be reported as the status bound")
	}
	if (&VideoModel{}).statusBound() == nil {
		t.Fatal("statusBound() = nil, want the default bound")
	}
}
