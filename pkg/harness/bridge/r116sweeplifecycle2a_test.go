package bridge_test

import (
	"context"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// Round 116 lifecycle sweep, bridge wsConn: the peer dies or stalls at each
// state of a dialed connection, the caller closes during a read or a write.

func r116ws(srv *wstest.Server) harness.PortEndpoint {
	return harness.PortEndpoint{URL: "ws" + strings.TrimPrefix(srv.URL, "http")}
}

func r116within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(wstest.Bound):
		t.Fatalf("%s did not return within %v", what, wstest.Bound)
	}
}

func TestR116SweepLifecycle2aBridgeWsConn(t *testing.T) {
	dial := func(t *testing.T, srv *wstest.Server, o bridge.DialOptions) bridge.Conn {
		t.Helper()
		c, err := bridge.Dial(context.Background(), r116ws(srv), o)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	cells := []struct {
		name string
		run  func(t *testing.T, srv *wstest.Server, c bridge.Conn)
		deaf bool
	}{
		{"peer-drops-during-receive", func(t *testing.T, srv *wstest.Server, c bridge.Conn) {
			errc := make(chan error, 1)
			go func() { _, err := c.Receive(); errc <- err }()
			srv.Close()
			select {
			case err := <-errc:
				if err == nil {
					t.Fatal("Receive returned no error")
				}
			case <-time.After(wstest.Bound):
				t.Fatal("Receive blocked after the peer dropped")
			}
			r116within(t, "Send after the drop", func() { _ = c.Send([]byte("x")) })
			if _, err := c.Receive(); err == nil {
				t.Fatal("Receive after the drop returned no error")
			}
		}, false},
		{"close-during-receive", func(t *testing.T, srv *wstest.Server, c bridge.Conn) {
			errc := make(chan error, 1)
			go func() { _, err := c.Receive(); errc <- err }()
			r116within(t, "Close", func() { _ = c.Close() })
			select {
			case <-errc:
			case <-time.After(wstest.Bound):
				t.Fatal("Receive blocked after Close")
			}
		}, false},
		{"send-blocked-then-close", func(t *testing.T, srv *wstest.Server, c bridge.Conn) {
			big := make([]byte, 64<<20)
			errc := make(chan error, 1)
			go func() { errc <- c.Send(big) }()
			// The peer reads nothing: the write fails at its timeout, or Close
			// ends it, whichever is first; nothing waits forever.
			r116within(t, "Close with a send in flight", func() { _ = c.Close() })
			select {
			case <-errc:
			case <-time.After(wstest.Bound):
				t.Fatal("Send blocked after Close")
			}
		}, true},
		{"close-twice-concurrent-with-send", func(t *testing.T, srv *wstest.Server, c bridge.Conn) {
			var wg sync.WaitGroup
			for i := 0; i < 4; i++ {
				wg.Add(2)
				go func() { defer wg.Done(); _ = c.Close() }()
				go func() { defer wg.Done(); _ = c.Send([]byte("x")) }()
			}
			r116within(t, "concurrent Close and Send", wg.Wait)
			if rc, ok := c.(interface{ CloseWithReason(int, string) error }); ok {
				r116within(t, "CloseWithReason after Close", func() { _ = rc.CloseWithReason(1000, "x") })
			}
		}, false},
	}
	for _, cell := range cells {
		t.Run(cell.name, func(t *testing.T) {
			base := runtime.NumGoroutine()
			var srv *wstest.Server
			if cell.deaf {
				srv = wstest.Deaf(t)
			} else {
				srv = wstest.Silent(t)
			}
			c := dial(t, srv, bridge.DialOptions{WriteTimeout: 500 * time.Millisecond})
			cell.run(t, srv, c)
			r116within(t, "Close", func() { _ = c.Close() })
			r116within(t, "second Close", func() { _ = c.Close() })
			srv.Close()
			wstest.Settled(t, base)
		})
	}
}

// Dial against a socket that accepts and never answers the handshake: the
// open timeout and a ctx cancel both end it and leave nothing behind.
func TestR116SweepLifecycle2aBridgeDialNeverAnswered(t *testing.T) {
	for _, mode := range []string{"open-timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			base := runtime.NumGoroutine()
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			accepted := make(chan net.Conn, 1)
			go func() {
				c, err := ln.Accept()
				if err == nil {
					accepted <- c
				}
			}()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			o := bridge.DialOptions{}
			if mode == "open-timeout" {
				o.OpenTimeout = 200 * time.Millisecond
			} else {
				go func() { <-accepted; cancel() }()
			}
			errc := make(chan error, 1)
			go func() {
				_, err := bridge.Dial(ctx, harness.PortEndpoint{URL: "ws://" + ln.Addr().String()}, o)
				errc <- err
			}()
			select {
			case err := <-errc:
				if err == nil {
					t.Fatal("Dial succeeded against a peer that never answered")
				}
			case <-time.After(wstest.Bound):
				t.Fatal("Dial blocked on a handshake nobody answers")
			}
			_ = ln.Close()
			wstest.Settled(t, base)
		})
	}
}
