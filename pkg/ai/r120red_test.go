package ai

import (
	"context"
	"net"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r120redFaultConn is the connection a dial hook returns: Read and Write fault
// once armed.
type r120redFaultConn struct {
	net.Conn
	armed *atomic.Pointer[func()]
	on    string // "read" or "write"
}

func (c r120redFaultConn) Read(b []byte) (int, error) {
	if f := c.armed.Load(); f != nil && c.on == "read" {
		(*f)()
	}
	return c.Conn.Read(b)
}

func (c r120redFaultConn) Write(b []byte) (int, error) {
	if f := c.armed.Load(); f != nil && c.on == "write" {
		(*f)()
	}
	return c.Conn.Write(b)
}

// Round 120 (class sweep): the realtime WebSocket's read and binary-write
// goroutines reach the dialled connection (a dial hook may wrap it: caller
// code). A panic of any value or runtime.Goexit there must be the call's error
// (a receive error that is final, a send error), not the end of the process,
// and must release the send semaphore.
func TestR120redRealtimeConnFaultsAreTheCallsError(t *testing.T) {
	kinds := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, on := range []string{"read", "write"} {
		for _, k := range kinds {
			on, k := on, k
			cells = append(cells, faultcell.Cell{Name: on + "-" + k.Name, Run: func(t *testing.T) {
				var armed atomic.Pointer[func()]
				restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn { return r120redFaultConn{Conn: c, armed: &armed, on: on} })
				defer restore()
				hold := make(chan struct{})
				defer close(hold)
				ts := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) { <-hold }))
				defer ts.Close()
				conn, err := WebSocketRealtimeDialer{}.Dial(context.Background(), provider.WebSocketConfig{URL: "ws" + strings.TrimPrefix(ts.URL, "http")})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { armed.Store(nil); _ = conn.Close() }()
				f := k.Fire
				armed.Store(&f)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				var callErr error
				if on == "read" {
					_, callErr = conn.Receive(ctx)
					// final: a later receive returns the same error at once
					if _, again := conn.Receive(ctx); again == nil || ctx.Err() != nil {
						t.Fatalf("second Receive = %v (ctx %v), want the final error at once", again, ctx.Err())
					}
				} else {
					callErr = conn.(*xNetWebSocketConn).SendBinary(ctx, []byte("x"))
					// the semaphore was released: a second send does not wait
					if again := conn.(*xNetWebSocketConn).SendBinary(ctx, []byte("y")); again == nil || ctx.Err() != nil {
						t.Fatalf("second SendBinary = %v (ctx %v), want an error at once", again, ctx.Err())
					}
				}
				if callErr == nil || ctx.Err() != nil {
					t.Fatalf("call error = %v (ctx %v), want the fault as the error", callErr, ctx.Err())
				}
				if !strings.Contains(callErr.Error(), "panicked") && !strings.Contains(callErr.Error(), "Goexit") {
					t.Fatalf("call error %q does not name the fault", callErr)
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
