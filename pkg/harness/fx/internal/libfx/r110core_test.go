package libfx

import (
	"net/http"
	"runtime"
	"testing"
	"time"
)

func r110coreSettledGoroutines(want int) int {
	deadline := time.Now().Add(5 * time.Second)
	n := runtime.NumGoroutine()
	for n > want && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		n = runtime.NumGoroutine()
	}
	return n
}

// 7ab62fa09: a fetch or body-pump goroutine that ends early (runtime.Goexit)
// releases the guest and leaves no goroutine behind once the stream is closed.
func TestR110coreStreamGoroutinesEndAfterAbnormalExit(t *testing.T) {
	for name, fetch := range map[string]FetchFunc{
		"fetch goexit": func(*http.Request) (*http.Response, error) { runtime.Goexit(); return nil, nil },
		"body goexit": func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: goexitBody{}, Header: http.Header{}}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			mod := memoryGuest(t)
			inst, ctx := testInstance(t)
			inst.fetch = fetch
			base := runtime.NumGoroutine()
			for i := 0; i < 20; i++ {
				h := callHost(ctx, mod, streamOpen, putRequestArgs(t, mod, "GET", "https://ai-gateway.vercel.sh/x", "", "")...)
				stop := make(chan struct{})
				status := pollUntil(func() int32 { return callHost(ctx, mod, streamStatus, uint64(h), 0) }, 0, stop)
				select {
				case <-status:
				case <-time.After(releaseBound):
					close(stop)
					t.Fatalf("round %d: stream status was never released", i)
				}
				if name == "body goexit" {
					got := pollUntil(func() int32 { return callHost(ctx, mod, streamNext, uint64(h), 100, 64) }, -3, stop)
					expectRelease(t, "stream next", got, stop, -1)
				}
				callHost(ctx, mod, streamClose, uint64(h))
			}
			if n := r110coreSettledGoroutines(base); n > base {
				t.Fatalf("%d goroutines after 20 abnormal fetches, %d before", n, base)
			}
		})
	}
}
