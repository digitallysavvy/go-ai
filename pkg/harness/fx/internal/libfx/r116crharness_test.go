package libfx

import (
	"context"
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestR116sweepdroppedAllowlistFetchRejectsMistypedEntry(t *testing.T) {
	for _, bad := range []string{"ht!tp://bad", "no-scheme.example", "https://", ""} {
		_, err := NewAllowlistFetch(&http.Client{}, []string{"https://ok.example", bad})
		if err == nil || !strings.Contains(err.Error(), bad) {
			t.Errorf("entry %q: err = %v", bad, err)
		}
	}
	if _, err := NewAllowlistFetch(&http.Client{}, []string{"https://ok.example", "https://x.ai/cli/stable"}); err != nil {
		t.Fatal(err)
	}
}

// A caller-supplied Fetch (Options.Fetch / AgentOptions.Fetch) or response
// body that panics runs on a goroutine of its own: the panic must fail the
// request, not end the process.
type panicBody struct{}

func (panicBody) Read([]byte) (int, error) { panic("r116 body panic") }
func (panicBody) Close() error             { return nil }

func TestR116crharnessStreamReleasedWhenFetchPanics(t *testing.T) {
	mod := memoryGuest(t)
	inst, ctx := testInstance(t)
	inst.fetch = func(*http.Request) (*http.Response, error) { panic("r116 fetch panic") }
	h := callHost(ctx, mod, streamOpen, putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")...)
	stop := make(chan struct{})
	got := pollUntil(func() int32 { return callHost(ctx, mod, streamStatus, uint64(h), 0) }, 0, stop)
	expectRelease(t, "stream status after the fetch panicked", got, stop, -1)
	callHost(ctx, mod, streamClose, uint64(h))
}

func TestR116crharnessStreamReleasedWhenBodyPanics(t *testing.T) {
	mod := memoryGuest(t)
	inst, ctx := testInstance(t)
	inst.fetch = func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: panicBody{}, Header: http.Header{}}, nil
	}
	h := callHost(ctx, mod, streamOpen, putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")...)
	stop := make(chan struct{})
	status := pollUntil(func() int32 { return callHost(ctx, mod, streamStatus, uint64(h), 0) }, 0, stop)
	expectRelease(t, "stream status", status, stop, 1)
	got := pollUntil(func() int32 { return callHost(ctx, mod, streamNext, uint64(h), 100, 64) }, -3, stop)
	expectRelease(t, "stream next after the body panicked", got, stop, -1)
	callHost(ctx, mod, streamClose, uint64(h))
}

func TestR116crharnessHTTPRequestReleasedWhenFetchPanics(t *testing.T) {
	for name, fetch := range map[string]FetchFunc{
		"fetch": func(*http.Request) (*http.Response, error) { panic("r116 fetch panic") },
		"body": func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: panicBody{}, Header: http.Header{}}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			mod := memoryGuest(t)
			inst, ctx := testInstance(t)
			inst.fetch = fetch
			args := putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")
			got := make(chan int32, 1)
			go func() { got <- callHost(ctx, mod, httpRequest, append(args, 0, 100, 64)...) }()
			select {
			case r := <-got:
				if r != -1 {
					t.Fatalf("buffered request = %d, want -1", r)
				}
			case <-time.After(releaseBound):
				inst.abortHostEffects()
				t.Fatalf("buffered request still waiting after %v", releaseBound)
			}
		})
	}
}

// A panicking notification handler must not end the process: the core
// stops with an error and Done closes.
func TestR116crharnessNotificationHandlerPanics(t *testing.T) {
	line := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","n":1}}` + "\n"
	for name, opts := range map[string]Options{
		"OnNotification": {OnNotification: func(string, json.RawMessage) { panic("r116 notification panic") }},
		"OnGuestNotification": {OnGuestNotification: func(context.Context, string, json.RawMessage, int) {
			panic("r116 guest notification panic")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			wasm := pinnedGuest(code(
				fdCall(t, "fd_write", 1, 1032, 1104),
				fdCall(t, "fd_read", 0, 1024, 1100),
			), lineData(line))
			e := startFake(t, wasm, opts)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = e.Close(ctx)
			waitDone(t, e)
			testwait.Recv(t, e.dispatched)
			if name == "OnNotification" && (e.Err() == nil || !strings.Contains(e.Err().Error(), "OnNotification panicked")) {
				t.Fatalf("engine error = %v, want the handler panic", e.Err())
			}
		})
	}
}
