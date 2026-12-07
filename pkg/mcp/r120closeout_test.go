package mcp

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// Round 120 closeout: the response body of the caller's SSEClient is closed by
// the done of the reader goroutine, isolated, not by a defer of the reader. A
// Close that panics (any value) or ends the goroutine is reported through
// OnError like a fault of the reader; release and the background join still run
// exactly once, in the old order (Close, the request error, release), and a Close
// that works reports nothing.
func TestR120closeoutPOSTResponseBodyCloseFault(t *testing.T) {
	faults := map[string]func(){
		"none":         nil,
		"panic-string": func() { panic("close boom") },
		"goexit":       func() { runtime.Goexit() },
	}
	for _, pv := range panicvals.All() {
		v := pv.V
		faults["panic-"+pv.Name] = func() { panic(v) }
	}
	for name, fire := range faults {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var reported []error
			tr := NewHTTPTransport(HTTPTransportConfig{URL: "http://127.0.0.1:1", OnError: func(err error) { mu.Lock(); reported = append(reported, err); mu.Unlock() }})
			tr.bg.add() // the goroutine's own slot, released by bgDone
			var order []string
			var released atomic.Int32
			st := &mcpSSEResponse{stopBody: func() {
				mu.Lock()
				order = append(order, "close")
				mu.Unlock()
				if fire != nil {
					fire()
				}
			}}
			ctx := context.Background()
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				tr.finishMCPHTTPSSEMessages(ctx, nil, func() {
					mu.Lock()
					order = append(order, "release")
					mu.Unlock()
					released.Add(1)
				}, nil, st, nil)
			}()
			select {
			case <-finished:
			case <-time.After(60 * time.Second): // failure net only
				t.Fatal("HANG: the done never returned")
			}
			waited := make(chan struct{})
			go func() { tr.bg.wait(); close(waited) }()
			select {
			case <-waited:
			case <-time.After(60 * time.Second):
				t.Fatal("HANG: the background join was not released")
			}
			mu.Lock()
			defer mu.Unlock()
			if released.Load() != 1 || len(order) != 2 || order[0] != "close" || order[1] != "release" {
				t.Fatalf("order = %v (release %d), want close then release once", order, released.Load())
			}
			if fire == nil {
				if len(reported) != 0 {
					t.Fatalf("a Close that works reported %v", reported)
				}
				return
			}
			if len(reported) != 1 {
				t.Fatalf("reported %d errors, want the fault of the Close once", len(reported))
			}
		})
	}
}
