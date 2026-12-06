package libfx

import (
	"context"
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// Round 120 confC: the callers' host callbacks that run ON the guest goroutine
// (OnGuestNotification here) and the dispatcher's OnNotification, in every
// fault kind: the engine ends, Close and Done return, the error names the fault
// once, nothing is left running.
func TestR120confCEngineCallbackFaultMatrix(t *testing.T) {
	type kind struct {
		name string
		do   func()
	}
	kinds := []kind{{"goexit", func() { runtime.Goexit() }}, {"nil", func() { panic(nil) }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, kind{v.Name, func() { panic(v.V) }})
	}
	line := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","n":1}}` + "\n"
	cells := 0
	for _, site := range []string{"guest-notification", "notification"} {
		for _, k := range kinds {
			cells++
			site, k := site, k
			t.Run(site+"/"+k.name, func(t *testing.T) {
				snap := gosnap.Take()
				wasm := pinnedGuest(code(
					fdCall(t, "fd_write", 1, 1032, 1104),
					fdCall(t, "fd_read", 0, 1024, 1100),
				), lineData(line))
				opts := Options{}
				if site == "notification" {
					opts.OnNotification = func(string, json.RawMessage) { k.do() }
				} else {
					opts.OnGuestNotification = func(context.Context, string, json.RawMessage, int) { k.do() }
				}
				e := startFake(t, wasm, opts)
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = e.Close(ctx)
				waitDone(t, e)
				testwait.Recv(t, e.dispatched)
				if e.Err() == nil {
					t.Fatalf("a %s fault in %s left the engine looking clean", k.name, site)
				}
				if site == "guest-notification" && k.name != "goexit" && !strings.Contains(e.Err().Error(), "OnGuestNotification panicked") {
					t.Fatalf("engine error = %v, want the handler panic", e.Err())
				}
				snap.Settled(t)
			})
		}
	}
	t.Logf("cells: %d", cells)
}
