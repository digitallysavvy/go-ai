package bridge

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Second pass over the B1 fix: the fault happens on EVERY call of every
// connection the channel gets (so also during reconnects, on the close of the
// failed socket and on the resume send). The reconnect budget is finite: the
// channel must end terminally (Done closes, OnClose fires once), nothing
// hangs, no goroutine is left, the process survives. Run in a child process.

type r118alwaysConn struct {
	*fakeConn
	target string
	fault  func()
}

func (c *r118alwaysConn) trip(m string) {
	if m == c.target {
		c.fault()
	}
}
func (c *r118alwaysConn) Receive() ([]byte, error) { c.trip("Receive"); return c.fakeConn.Receive() }
func (c *r118alwaysConn) Send(d []byte) error      { c.trip("Send"); return c.fakeConn.Send(d) }
func (c *r118alwaysConn) Close() error             { _ = c.fakeConn.Close(); c.trip("Close"); return nil }
func (c *r118alwaysConn) Ping() error              { c.trip("Ping"); return nil }
func (c *r118alwaysConn) BytesRead() int64         { c.trip("BytesRead"); return 0 }

func r118AlwaysCell(t *testing.T, target string, f r118Fault) {
	t.Helper()
	snap := gosnap.Take()
	conns := newConnector()
	var reports atomic.Int32
	var closes atomic.Int32
	tick := make(chan time.Time)
	stop := make(chan struct{})
	opts := ChannelOptions{
		Connect: func(context.Context) (Conn, error) {
			c, _ := conns.connect(context.Background())
			return &r118alwaysConn{fakeConn: c.(*fakeConn), target: target, fault: f.do}, nil
		},
		Decode:        decodeFake,
		Reconnect:     testReconnect(),
		KeepAlive:     -1,
		OnBridgeError: func(*harness.ErrorPart) { reports.Add(1) },
	}
	if target == "Ping" || target == "BytesRead" {
		opts.KeepAlive = time.Hour
	}
	ch := NewChannel(opts)
	ch.newTicker = func(time.Duration) (<-chan time.Time, func()) { return tick, func() {} }
	go func() {
		for {
			select {
			case tick <- time.Now():
			case <-stop:
				return
			}
		}
	}()
	ch.OnClose(func(int, string) { closes.Add(1) })
	ctx, cancel := context.WithTimeout(context.Background(), r118Net)
	defer cancel()
	if err := ch.Open(ctx, false); err != nil {
		t.Fatalf("%s/%s: open: %v", target, f.name, err)
	}
	if target == "Send" {
		_ = ch.Send(ResumeCommand{LastSeenEventID: 1})
	}
	// A socket that fails right after it connects is reconnected again and
	// again (the budget restarts with every successful connect, as for a
	// flapping server): progress is the oracle, not an end.
	if target != "Send" {
		deadline := time.Now().Add(r118Net)
		for conns.count() < 5 {
			if time.Now().After(deadline) {
				t.Fatalf("%s/%s: HANG: no reconnect progress (%d sockets)", target, f.name, conns.count())
			}
			if target == "Close" {
				conns.current().drop() // every socket is dropped by the peer; closing the failed one faults
			}
			time.Sleep(time.Millisecond)
		}
	}
	ch.Close()
	select {
	case <-ch.Done():
	case <-time.After(r118Net):
		t.Fatalf("%s/%s: HANG: Close did not end the channel", target, f.name)
	}
	close(stop)
	snap.Settled(t)
	if closes.Load() > 1 {
		t.Fatalf("%s/%s: OnClose fired %d times", target, f.name, closes.Load())
	}
}

func TestR118bridgeFaultEveryCallChild(t *testing.T) {
	if os.Getenv("R118_CHILD") == "" {
		t.Skip("child")
	}
	n := 0
	for _, target := range []string{"Receive", "Close", "Send", "Ping", "BytesRead"} {
		for _, f := range r118Faults {
			n++
			r118AlwaysCell(t, target, f)
			if t.Failed() {
				return
			}
		}
	}
	fmt.Println("R118_CELLS", n)
}

func TestR118bridgeFaultEveryCall(t *testing.T) {
	if testing.Short() {
		t.Skip("child process")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestR118bridgeFaultEveryCallChild$", "-test.v")
	cmd.Env = append(os.Environ(), "R118_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		tail := string(out)
		if len(tail) > 3000 {
			tail = tail[len(tail)-3000:]
		}
		t.Fatalf("the child process did not survive / a cell failed (%v):\n%s", err, tail)
	}
	t.Logf("%s", strings.TrimSpace(string(out[strings.Index(string(out), "R118_CELLS"):])))
}
