package bridge

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Round 118 harness (B1): a caller's Conn / Connect / Decode / listener /
// callback that panics or ends its goroutine (runtime.Goexit) on a goroutine
// of the channel is a routed fault exactly once: no process kill, no hang, no
// leaked goroutine. The matrix is fault kind x caller entry point; it runs in
// a child process so that a process kill is a failure of the parent.

type r118BadErr struct{}

func (r118BadErr) Error() string { panic("Error method panics") }

type r118Fault struct {
	name string
	do   func()
}

var r118Faults = []r118Fault{
	{"panic-string", func() { panic("r118 fault") }},
	{"panic-nil", func() { panic(nil) }},
	{"panic-error-whose-Error-panics", func() { panic(r118BadErr{}) }},
	{"goexit", func() { runtime.Goexit() }},
}

// r118Targets is every caller-supplied entry point of the channel that runs on
// a goroutine the channel starts or on a goroutine that must go on afterwards.
var r118Targets = []string{"Receive", "Send", "Close", "CloseWithReason", "Ping", "BytesRead", "Connect", "Decode", "Listener", "OnDebug", "OnDiagnostic", "OnBridgeError", "OnClose", "OnSent"}

// r118FaultConn is a fakeConn whose target method misbehaves once.
type r118FaultConn struct {
	*fakeConn
	target string
	fault  func()
	fired  *atomic.Int32
}

func (c *r118FaultConn) trip(m string) {
	if m == c.target && c.fired.Add(1) == 1 {
		c.fault()
	}
}
func (c *r118FaultConn) Receive() ([]byte, error) { c.trip("Receive"); return c.fakeConn.Receive() }
func (c *r118FaultConn) Send(d []byte) error      { c.trip("Send"); return c.fakeConn.Send(d) }
func (c *r118FaultConn) Close() error {
	_ = c.fakeConn.Close() // the socket is closed even when the caller's Close then fails
	c.trip("Close")
	return nil
}
func (c *r118FaultConn) CloseWithReason(int, string) error {
	_ = c.fakeConn.Close()
	c.trip("CloseWithReason")
	return nil
}
func (c *r118FaultConn) Ping() error      { c.trip("Ping"); return nil }
func (c *r118FaultConn) BytesRead() int64 { c.trip("BytesRead"); return 0 }

const r118Net = 30 * time.Second // failure net only

func r118Cell(t *testing.T, target string, f r118Fault) {
	t.Helper()
	snap := gosnap.Take()
	var fired atomic.Int32
	var reportsMu sync.Mutex
	var reports []string
	report := func(p *harness.ErrorPart) {
		reportsMu.Lock()
		reports = append(reports, fmt.Sprint(p.Error))
		reportsMu.Unlock()
	}
	conns := newConnector()
	connects := 0
	var cmu sync.Mutex
	connect := func(context.Context) (Conn, error) {
		cmu.Lock()
		connects++
		n := connects
		cmu.Unlock()
		if target == "Connect" && n == 1 && fired.Add(1) == 1 {
			f.do()
		}
		c, _ := conns.connect(context.Background())
		if n == 1 {
			return &r118FaultConn{fakeConn: c.(*fakeConn), target: target, fault: f.do, fired: &fired}, nil
		}
		return c, nil
	}
	tick := make(chan time.Time)
	stopTicks := make(chan struct{})
	opts := ChannelOptions{Connect: connect, Decode: decodeFake, Reconnect: testReconnect(), KeepAlive: -1, OnBridgeError: report}
	if target == "Ping" || target == "BytesRead" {
		opts.KeepAlive = time.Hour // ticks come from the fake ticker below
	}
	var delivered atomic.Int32
	switch target {
	case "Decode":
		var once atomic.Int32
		opts.Decode = func(d []byte) (OutboundMessage, *float64, error) {
			if once.Add(1) == 1 {
				f.do()
			}
			return decodeFake(d)
		}
	case "OnDebug":
		var once atomic.Int32
		opts.OnDebug = func(ev ChannelDebugEvent) {
			if ev.Event != DebugCallbackPanic && once.Add(1) == 1 {
				f.do()
			}
		}
	case "OnDiagnostic":
		var once atomic.Int32
		opts.OnDiagnostic = func(OutboundMessage) {
			if once.Add(1) == 1 {
				f.do()
			}
		}
	case "OnBridgeError":
		var once atomic.Int32
		opts.OnBridgeError = func(*harness.ErrorPart) {
			if once.Add(1) == 1 {
				f.do()
			}
		}
	}
	ch := NewChannel(opts)
	ch.newTicker = func(time.Duration) (<-chan time.Time, func()) { return tick, func() {} }
	go func() { // drives the heartbeat ticks (no wall clock: one tick as soon as it is taken)
		for {
			select {
			case tick <- time.Now():
			case <-stopTicks:
				return
			}
		}
	}()
	var stopOnce sync.Once
	endTicks := func() { stopOnce.Do(func() { close(stopTicks) }) }
	defer endTicks()

	ctx, cancel := context.WithTimeout(context.Background(), r118Net)
	defer cancel()
	err := ch.Open(ctx, false)
	if target == "Connect" {
		if err == nil {
			t.Fatalf("%s/%s: Open succeeded although Connect failed", target, f.name)
		}
		if ctx.Err() != nil {
			t.Fatalf("%s/%s: HANG: Open waited for the failed Connect", target, f.name)
		}
		ch.Close()
		endTicks()
		snap.Settled(t)
		return
	}
	if err != nil {
		t.Fatalf("%s/%s: open: %v", target, f.name, err)
	}
	ch.On("text-delta", func(Event) {
		if target == "Listener" && fired.Add(1) == 1 {
			f.do()
		}
		delivered.Add(1)
	})
	first := conns.current()
	waitCond := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(r118Net)
		for !cond() {
			if time.Now().After(deadline) {
				reportsMu.Lock()
				t.Fatalf("%s/%s: HANG: %s (reports %v, fired %d, connects %d)", target, f.name, what, reports, fired.Load(), connects)
			}
			time.Sleep(time.Millisecond)
		}
	}
	reportedOnce := func() {
		t.Helper()
		waitCond("the fault was never reported", func() bool { reportsMu.Lock(); defer reportsMu.Unlock(); return len(reports) >= 1 })
		time.Sleep(20 * time.Millisecond) // a second report would arrive now
		reportsMu.Lock()
		defer reportsMu.Unlock()
		n := 0
		for _, r := range reports {
			if strings.Contains(r, "panicked") || strings.Contains(r, "Goexit") {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%s/%s: the fault was reported %d times, want exactly once: %v", target, f.name, n, reports)
		}
	}
	switch target {
	case "Receive", "BytesRead", "Ping":
		reportedOnce()
		waitCond("no reconnect after the failed socket", func() bool { return conns.count() >= 2 })
	case "Send":
		_ = ch.Send(ResumeCommand{LastSeenEventID: 1})
		reportedOnce()
	case "OnSent":
		_ = ch.SendWithOptions(ResumeCommand{LastSeenEventID: 1}, SendOptions{OnSent: func() {
			if fired.Add(1) == 1 {
				f.do()
			}
		}})
		reportedOnce()
	case "Close":
		ch.Close()
		reportedOnce()
	case "CloseWithReason":
		testwait.Recv(t, ch.Suspend())
		reportedOnce()
	case "Decode":
		first.deliver(map[string]any{"type": "text-delta", "delta": "a"}, 1)
		first.deliver(map[string]any{"type": "text-delta", "delta": "b"}, 2)
		waitCond("the frame after the failed decode never arrived", func() bool { return delivered.Load() >= 1 })
	case "Listener":
		first.deliver(map[string]any{"type": "text-delta", "delta": "a"}, 1)
		first.deliver(map[string]any{"type": "text-delta", "delta": "b"}, 2)
		waitCond("the frame after the failed listener never arrived", func() bool { return delivered.Load() >= 1 })
		reportedOnce()
	case "OnDebug":
		first.drop()
		waitCond("no reconnect after the failed debug callback", func() bool { return conns.count() >= 2 })
		reportedOnce()
	case "OnDiagnostic":
		first.deliver(map[string]any{"type": "sandbox-log"}, 1)
		first.deliver(map[string]any{"type": "text-delta", "delta": "b"}, 2)
		waitCond("the frame after the failed diagnostic callback never arrived", func() bool { return delivered.Load() >= 1 })
		reportedOnce()
	case "OnBridgeError":
		first.deliver(map[string]any{"type": "error", "error": "x"}, 1)
		first.deliver(map[string]any{"type": "text-delta", "delta": "b"}, 2)
		waitCond("the frame after the failed error callback never arrived", func() bool { return delivered.Load() >= 1 })
	case "OnClose":
		var once atomic.Int32
		ch.OnClose(func(int, string) {
			if once.Add(1) == 1 {
				f.do()
			}
		})
		ch.Close()
		reportedOnce()
	}
	ch.Close()
	endTicks()
	snap.Settled(t)
}

func TestR118bridgeFaultMatrixChild(t *testing.T) {
	if os.Getenv("R118_CHILD") == "" {
		t.Skip("child of TestR118bridgeFaultMatrix")
	}
	cells := 0
	for _, target := range r118Targets {
		for _, f := range r118Faults {
			cells++
			r118Cell(t, target, f)
			if t.Failed() {
				return
			}
		}
	}
	fmt.Println("R118_CELLS", cells)
}

func TestR118bridgeFaultMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("child process")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestR118bridgeFaultMatrixChild$", "-test.v")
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

// Every method of the caller-implemented interfaces the channel calls is a
// target of the matrix: a new method of Conn, reasonCloser or heartbeatConn
// fails here until it has cells.
func TestR118bridgeFaultMatrixCoversEveryCallerInterfaceMethod(t *testing.T) {
	covered := map[string]bool{}
	for _, tg := range r118Targets {
		covered[tg] = true
	}
	for _, it := range []reflect.Type{reflect.TypeOf((*Conn)(nil)).Elem(), reflect.TypeOf((*reasonCloser)(nil)).Elem(), reflect.TypeOf((*heartbeatConn)(nil)).Elem()} {
		for i := 0; i < it.NumMethod(); i++ {
			if m := it.Method(i).Name; !covered[m] {
				t.Errorf("%s.%s has no cell in r118Targets", it.Name(), m)
			}
		}
	}
}
