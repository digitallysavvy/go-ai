package libfx

import (
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"net/http"
	"runtime"
	"testing"
	"time"
)

// The guest polls stream status and next until they settle. These tests pin
// that every way a fetch or body-pump goroutine can end (return, error,
// runtime.Goexit as t.Fatal does in a test RoundTripper, or an abort of the
// effect) releases that poll. The guest loop runs on its own goroutine and
// reports on a channel; the 10 s bound only turns a regression into a failure
// instead of a hung test binary.
const releaseBound = 10 * time.Second

// pollUntil calls fn the way the guest does, until it returns something other
// than keepPolling, and sends that on the returned channel. Closing stop ends
// the loop for a regression, so the goroutine does not outlive the test.
func pollUntil(fn func() int32, keepPolling int32, stop <-chan struct{}) <-chan int32 {
	out := make(chan int32, 1)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if r := fn(); r != keepPolling {
				out <- r
				return
			}
		}
	}()
	return out
}

func expectRelease(t *testing.T, what string, got <-chan int32, stop chan struct{}, want int32) {
	t.Helper()
	select {
	case r := <-got:
		if r != want {
			t.Fatalf("%s = %d, want %d", what, r, want)
		}
	case <-time.After(releaseBound):
		close(stop)
		t.Fatalf("%s: the guest was still waiting after %v", what, releaseBound)
	}
}

func TestStreamStatusReleasedWhenFetchGoexits(t *testing.T) {
	mod := memoryGuest(t)
	inst, ctx := testInstance(t)
	inst.fetch = func(*http.Request) (*http.Response, error) {
		runtime.Goexit()
		return nil, nil
	}
	h := callHost(ctx, mod, streamOpen, putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")...)
	stop := make(chan struct{})
	got := pollUntil(func() int32 { return callHost(ctx, mod, streamStatus, uint64(h), 0) }, 0, stop)
	expectRelease(t, "stream status after the fetch goroutine exited", got, stop, -1)
	// next on the failed stream fails too, and close still works.
	if r := callHost(ctx, mod, streamNext, uint64(h), 100, 64); r != -1 {
		t.Fatalf("next on the failed stream = %d, want -1", r)
	}
	callHost(ctx, mod, streamClose, uint64(h))
}

func TestStreamNextReleasedWhenBodyReadGoexits(t *testing.T) {
	mod := memoryGuest(t)
	inst, ctx := testInstance(t)
	inst.fetch = func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: goexitBody{}, Header: http.Header{}}, nil
	}
	h := callHost(ctx, mod, streamOpen, putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")...)
	stop := make(chan struct{})
	status := pollUntil(func() int32 { return callHost(ctx, mod, streamStatus, uint64(h), 0) }, 0, stop)
	expectRelease(t, "stream status", status, stop, 1)
	got := pollUntil(func() int32 { return callHost(ctx, mod, streamNext, uint64(h), 100, 64) }, -3, stop)
	expectRelease(t, "stream next after the body pump exited", got, stop, -1)
	callHost(ctx, mod, streamClose, uint64(h))
}

type goexitBody struct{}

func (goexitBody) Read([]byte) (int, error) { runtime.Goexit(); return 0, nil }
func (goexitBody) Close() error             { return nil }

func TestStreamStatusReleasedByAbortWhenFetchIgnoresContext(t *testing.T) {
	mod := memoryGuest(t)
	inst, ctx := testInstance(t)
	entered := make(chan struct{})
	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })
	inst.fetch = func(*http.Request) (*http.Response, error) {
		close(entered)
		testwait.Recv(t, unblock) // ignores req.Context(), like a broken custom Fetch
		return nil, errors.New("late")
	}
	h := callHost(ctx, mod, streamOpen, putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")...)
	testwait.Recv(t, entered)
	stop := make(chan struct{})
	got := pollUntil(func() int32 { return callHost(ctx, mod, streamStatus, uint64(h), 0) }, 0, stop)
	inst.abortHostEffects()
	expectRelease(t, "stream status after abort", got, stop, -2)
}

func TestHTTPRequestReleasedWhenFetchGoexits(t *testing.T) {
	mod := memoryGuest(t)
	inst, ctx := testInstance(t)
	inst.fetch = func(*http.Request) (*http.Response, error) {
		runtime.Goexit()
		return nil, nil
	}
	args := putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")
	got := make(chan int32, 1)
	go func() { got <- callHost(ctx, mod, httpRequest, append(args, 0, 100, 64)...) }()
	select {
	case r := <-got:
		if r != -1 {
			t.Fatalf("buffered request = %d, want -1", r)
		}
	case <-time.After(releaseBound):
		inst.abortHostEffects() // frees the blocked call; the test has already failed
		t.Fatalf("buffered request still waiting after %v with the fetch goroutine gone", releaseBound)
	}
}
