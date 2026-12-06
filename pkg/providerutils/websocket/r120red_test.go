package websocket

import (
	"context"
	"net"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// deadlineFaultConn is the connection a DialOptions.WrapConn hook returns:
// its SetReadDeadline faults once armed.
type deadlineFaultConn struct {
	net.Conn
	fire func()
}

func (c deadlineFaultConn) SetReadDeadline(t time.Time) error {
	c.fire()
	return c.Conn.SetReadDeadline(t)
}

// Round 120 (class sweep): ReceiveFrames unblocks a pending read from a
// context AfterFunc through conn.SetReadDeadline, which reaches the wrapped
// connection (caller code). A panic (any value) or runtime.Goexit there must
// not end the process (before: the AfterFunc goroutine had no guard).
func TestR120redReceiveFramesDeadlineHookFaultNeverKillsTheProcess(t *testing.T) {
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
			hold := make(chan struct{})
			defer close(hold)
			ts := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) { <-hold }))
			defer ts.Close()
			conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{
				WrapConn: func(c net.Conn) net.Conn {
					return deadlineFaultConn{Conn: c, fire: func() { once.Do(func() { close(fired) }); k.Fire() }}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			out := make(chan Frame)
			returned := make(chan struct{})
			go func() { defer close(returned); ReceiveFrames(ctx, conn, out) }()
			cancel()
			<-fired
			// the hook's fault means the deadline was never set: the owner
			// closes the connection, which ends the read
			_ = conn.Close()
			<-returned
		}})
	}
	faultcell.RunAll(t, cells)
}
