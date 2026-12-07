package websocket

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
	"golang.org/x/net/websocket"
)

// r118csConn is the caller's net.Conn wrapper (DialOptions.WrapConn): once
// armed, its Read or Write faults.
type r118csConn struct {
	net.Conn
	armed *atomic.Bool
	site  string // read | write
	do    func()
}

func (c *r118csConn) Read(p []byte) (int, error) {
	if c.site == "read" && c.armed.Load() {
		c.do()
	}
	return c.Conn.Read(p)
}

func (c *r118csConn) Write(p []byte) (int, error) {
	if c.site == "write" && c.armed.Load() {
		c.do()
	}
	return c.Conn.Write(p)
}

// Round 118 caller sweep: the caller's net.Conn wrapper (DialOptions.WrapConn)
// is called on goroutines this package starts: the handshake of Dial, Receive,
// Send. A fault there is the call's error.
func TestR118callersweepWrapConnCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range faultcell.Faults {
		for _, phase := range []string{"handshake", "receive", "send"} {
			f, phase := f, phase
			site := "write"
			if phase == "receive" {
				site = "read"
			}
			cells = append(cells, faultcell.Cell{Name: "wrapconn/" + phase + "/" + f.Name, Run: func(t *testing.T) {
				srv := wstest.Silent(t)
				var armed atomic.Bool
				armed.Store(phase == "handshake")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var conn *websocket.Conn
				var err error
				faultcell.Within(t, "Dial", func() {
					conn, err = Dial(ctx, "ws"+srv.URL[len("http"):], DialOptions{WrapConn: func(c net.Conn) net.Conn {
						return &r118csConn{Conn: c, armed: &armed, site: site, do: f.Fire}
					}})
				})
				if phase == "handshake" {
					if err == nil || !faultcell.IsFaultText(err.Error()) {
						t.Fatalf("Dial error = %v, want the fault", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				defer func() { armed.Store(false); _ = CloseConn(conn) }()
				armed.Store(true)
				switch phase {
				case "receive":
					faultcell.Within(t, "Receive", func() { _, err = Receive(ctx, conn) })
				case "send":
					faultcell.Within(t, "Send", func() { err = Send(ctx, conn, "x") })
				}
				if err == nil || !faultcell.IsFaultText(err.Error()) {
					t.Fatalf("%s error = %v, want the fault", phase, err)
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
