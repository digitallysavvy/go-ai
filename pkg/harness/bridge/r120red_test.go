package bridge_test

import (
	"context"
	"net"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
)

// abortFaultConn is the connection a dial hook returns: SetReadDeadline to a
// moment that has passed (the abort of a cancelled Dial) faults.
type abortFaultConn struct {
	net.Conn
	fire func()
}

func (c abortFaultConn) SetReadDeadline(t time.Time) error {
	if !t.IsZero() && !t.After(time.Now()) {
		c.fire()
	}
	return c.Conn.SetReadDeadline(t)
}

// Round 120 (class sweep): a Dial that waits for bridge-hello is aborted by a
// cancelled ctx through ws.SetReadDeadline, which reaches the wrapped
// connection (caller code) on a context AfterFunc goroutine. A panic (any
// value) or runtime.Goexit there must not end the process, and the Dial must
// still return the abort (the pending read is ended by closing the dialled
// connection).
func TestR120redDialAbortDeadlineHookFault(t *testing.T) {
	kinds := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, k := range kinds {
		k := k
		cells = append(cells, faultcell.Cell{Name: k.Name, Run: func(t *testing.T) {
			fired := make(chan struct{})
			var once sync.Once
			restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn {
				return abortFaultConn{Conn: c, fire: func() { once.Do(func() { close(fired) }); k.Fire() }}
			})
			defer restore()
			hold := make(chan struct{})
			defer close(hold)
			ts := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) { <-hold }))
			defer ts.Close()
			ctx, cancel := context.WithCancel(context.Background())
			errc := make(chan error, 1)
			go func() {
				_, err := bridge.Dial(ctx, harness.PortEndpoint{URL: "ws" + strings.TrimPrefix(ts.URL, "http")}, bridge.DialOptions{WaitForHello: true})
				errc <- err
			}()
			time.Sleep(200 * time.Millisecond) // the Dial is in its hello read
			cancel()
			select {
			case err := <-errc:
				if err == nil {
					t.Fatal("Dial returned no error after its ctx was cancelled")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("Dial still blocked after its ctx was cancelled")
			}
			select {
			case <-fired:
			default:
				t.Fatal("the deadline hook never ran: the cell proves nothing")
			}
		}})
	}
	faultcell.RunAll(t, cells)
}
