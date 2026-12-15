package bridge

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"golang.org/x/net/websocket"
)

// Ports of harness/src/utils/sandbox-channel-keepalive.test.ts (TS 04a8f3837e,
// 3334b4d34b). portcarryharHBConn plays the TS HeartbeatSocket; a pong is
// inbound bytes in Go, so the tests raise `bytes` where TS emits `pong`.

type portcarryharHBConn struct {
	*fakeConn
	pings   atomic.Int32
	bytes   atomic.Int64
	pingErr atomic.Pointer[error]
}

func (c *portcarryharHBConn) Ping() error {
	c.pings.Add(1)
	if e := c.pingErr.Load(); e != nil {
		return *e
	}
	return nil
}

func (c *portcarryharHBConn) BytesRead() int64 { return c.bytes.Load() }

func (c *portcarryharHBConn) isClosed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

type portcarryharHBConnector struct {
	mu    sync.Mutex
	conns []*portcarryharHBConn
}

func (c *portcarryharHBConnector) connect(context.Context) (Conn, error) {
	hc := &portcarryharHBConn{fakeConn: newFakeConn()}
	c.mu.Lock()
	c.conns = append(c.conns, hc)
	c.mu.Unlock()
	return hc, nil
}

func (c *portcarryharHBConnector) at(i int) *portcarryharHBConn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conns[i]
}

func (c *portcarryharHBConnector) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.conns)
}

// portcarryharHang is a hang net for waits on events (a tick handled, a
// ticker stopped); nothing in these tests waits for a heartbeat interval.
const portcarryharHang = 30 * time.Second

// portcarryharTick is an interval the channel is configured with; the fake
// ticker never waits for it, the tests deliver every tick themselves.
const portcarryharTick = time.Hour

type portcarryharTicker struct {
	c       chan time.Time
	stopped chan struct{}
	once    sync.Once
}

func (t *portcarryharTicker) isStopped() bool {
	select {
	case <-t.stopped:
		return true
	default:
		return false
	}
}

// portcarryharTicks replaces the channel's heartbeat ticker: one fake ticker
// per connection, ticks delivered by fire and handled before fire returns.
type portcarryharTicks struct {
	mu      sync.Mutex
	tickers []*portcarryharTicker
	settled chan struct{}
}

func newPortcarryharTicks() *portcarryharTicks {
	return &portcarryharTicks{settled: make(chan struct{}, 1024)}
}

func (k *portcarryharTicks) install(ch *Channel) {
	ch.newTicker = func(time.Duration) (<-chan time.Time, func()) {
		tk := &portcarryharTicker{c: make(chan time.Time), stopped: make(chan struct{})}
		k.mu.Lock()
		k.tickers = append(k.tickers, tk)
		k.mu.Unlock()
		return tk.c, func() { tk.once.Do(func() { close(tk.stopped) }) }
	}
	ch.tickSettled = func() {
		select {
		case k.settled <- struct{}{}:
		default:
		}
	}
}

func (k *portcarryharTicks) count() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.tickers)
}

func (k *portcarryharTicks) at(i int) *portcarryharTicker {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.tickers[i]
}

// fire delivers one tick to ticker i and returns once the heartbeat has
// handled it (a heartbeat that ended instead fails the test).
func (k *portcarryharTicks) fire(t *testing.T, i int) {
	t.Helper()
	tk := k.at(i)
	select {
	case tk.c <- time.Now():
	case <-tk.stopped:
		t.Fatalf("ticker %d is stopped: its heartbeat ended", i)
	case <-time.After(portcarryharHang):
		t.Fatalf("ticker %d: the heartbeat did not take the tick", i)
	}
	select {
	case <-k.settled:
	case <-time.After(portcarryharHang):
		t.Fatalf("ticker %d: the tick was not handled", i)
	}
}

// waitStopped returns once ticker i has been stopped (its heartbeat goroutine
// returned).
func (k *portcarryharTicks) waitStopped(t *testing.T, i int) {
	t.Helper()
	select {
	case <-k.at(i).stopped:
	case <-time.After(portcarryharHang):
		t.Fatalf("ticker %d was never stopped: the heartbeat is still running", i)
	}
}

func portcarryharChannel(t *testing.T, keepAlive time.Duration, onDebug func(ChannelDebugEvent)) (*Channel, *portcarryharHBConnector, *portcarryharTicks) {
	t.Helper()
	c := &portcarryharHBConnector{}
	ch := NewChannel(ChannelOptions{
		Connect:   c.connect,
		Decode:    decodeFake,
		KeepAlive: keepAlive,
		Reconnect: ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: 2 * time.Second},
		OnDebug:   onDebug,
	})
	k := newPortcarryharTicks()
	k.install(ch)
	t.Cleanup(ch.Close)
	return ch, c, k
}

// TS: "terminates after two unanswered pings and starts a fresh heartbeat on reconnect"
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > terminates after two unanswered pings and starts a fresh heartbeat on reconnect
func TestPortcarryharKeepAliveTerminatesSilentPeer(t *testing.T) {
	var mu sync.Mutex
	var events []string
	ch, c, k := portcarryharChannel(t, portcarryharTick, func(e ChannelDebugEvent) {
		mu.Lock()
		events = append(events, e.Event)
		mu.Unlock()
	})
	mustOpen(t, ch)
	first := c.at(0)
	k.fire(t, 0)
	k.fire(t, 0)
	if first.isClosed() {
		t.Fatal("the socket was closed before the third tick")
	}
	k.fire(t, 0) // two pings unanswered, no bytes: terminated
	if !first.isClosed() {
		t.Fatal("silent socket was not closed")
	}
	if got := first.pings.Load(); got != 2 {
		t.Fatalf("pings on the dead socket = %d, want 2", got)
	}
	// The retired socket's heartbeat is gone.
	k.waitStopped(t, 0)
	waitFor(t, portcarryharHang, func() bool { return c.count() == 2 && k.count() == 2 })
	k.fire(t, 1)
	if got := c.at(1).pings.Load(); got != 1 {
		t.Fatalf("pings on the new socket = %d, want 1 (a fresh heartbeat)", got)
	}
	if got := first.pings.Load(); got != 2 {
		t.Fatalf("pings after termination = %d, want 2", got)
	}
	waitFor(t, portcarryharHang, func() bool { mu.Lock(); defer mu.Unlock(); return len(events) >= 2 })
	mu.Lock()
	defer mu.Unlock()
	if events[0] != DebugReconnectAttempt || events[1] != DebugReconnected {
		t.Fatalf("debug events = %v", events)
	}
}

// TS: "keeps a responsive socket connected at the configured interval"
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > keeps a responsive socket connected at the configured interval
func TestPortcarryharKeepAliveKeepsRespondingPeer(t *testing.T) {
	var dmu sync.Mutex
	var debug []string
	ch, c, k := portcarryharChannel(t, portcarryharTick, func(e ChannelDebugEvent) { dmu.Lock(); debug = append(debug, e.Event); dmu.Unlock() })
	mustOpen(t, ch)
	s := c.at(0)
	for i := 1; i <= 6; i++ {
		k.fire(t, 0)
		if got := s.pings.Load(); got != int32(i) {
			t.Fatalf("pings after tick %d = %d", i, got)
		}
		s.bytes.Add(2) // the pong for that ping
	}
	if s.isClosed() || c.count() != 1 {
		t.Fatal("a responsive socket was terminated")
	}
	dmu.Lock()
	defer dmu.Unlock()
	if len(debug) != 0 {
		t.Fatalf("debug events = %v, want none", debug)
	}
}

// TS (3334b4d34b): "does not terminate a socket that is still receiving bytes"
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > does not terminate a socket that is still receiving bytes
func TestPortcarryharKeepAliveCountsInboundBytes(t *testing.T) {
	var dmu sync.Mutex
	var debug []string
	ch, c, k := portcarryharChannel(t, portcarryharTick, func(e ChannelDebugEvent) { dmu.Lock(); debug = append(debug, e.Event); dmu.Unlock() })
	mustOpen(t, ch)
	s := c.at(0)
	// A large frame still transferring: no pongs, bytes keep arriving.
	for i := 0; i < 10; i++ {
		s.bytes.Add(1024)
		k.fire(t, 0)
	}
	if s.isClosed() || c.count() != 1 {
		t.Fatal("a socket that still receives bytes was terminated")
	}
	dmu.Lock()
	if len(debug) != 0 {
		t.Fatalf("debug events = %v, want none", debug)
	}
	dmu.Unlock()
	// The transfer stalls: the usual two-unanswered-pings deadline applies.
	k.fire(t, 0)
	if s.isClosed() {
		t.Fatal("terminated one tick early")
	}
	k.fire(t, 0)
	if !s.isClosed() {
		t.Fatal("a stalled socket was not terminated")
	}
	waitFor(t, portcarryharHang, func() bool { return c.count() == 2 })
}

// TS: "disables keepalive when keepAliveMs is zero"
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > disables keepalive when keepAliveMs is zero
func TestPortcarryharKeepAliveDisabled(t *testing.T) {
	ch, c, k := portcarryharChannel(t, -1, nil)
	mustOpen(t, ch)
	if k.count() != 0 {
		t.Fatalf("a disabled heartbeat made %d tickers", k.count())
	}
	if c.at(0).pings.Load() != 0 || c.at(0).isClosed() {
		t.Fatal("a disabled heartbeat pinged or closed the socket")
	}
}

// TS: "leaves sockets without ping support unchanged"
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > leaves sockets without ping support unchanged
func TestPortcarryharKeepAliveSkipsConnWithoutPing(t *testing.T) {
	cn := newConnector()
	ch := newTestChannel(t, cn, nil)
	ch.keepAlive = portcarryharTick
	k := newPortcarryharTicks()
	k.install(ch)
	mustOpen(t, ch)
	if k.count() != 0 {
		t.Fatalf("a connection without ping support got %d heartbeats", k.count())
	}
	if cn.count() != 1 || cn.current().isClosedForTest() {
		t.Fatal("a connection without ping support was reconnected")
	}
}

func (c *fakeConn) isClosedForTest() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

// TS: "cleans up keepalive on close / suspend / beginClose": the heartbeat
// goroutine is over (its ticker stopped) and the socket was not pinged.
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > cleans up keepalive on %s
func TestPortcarryharKeepAliveStopsOnClose(t *testing.T) {
	for _, method := range []string{"close", "suspend", "beginClose"} {
		t.Run(method, func(t *testing.T) {
			ch, c, k := portcarryharChannel(t, portcarryharTick, nil)
			mustOpen(t, ch)
			if k.at(0).isStopped() {
				t.Fatal("the heartbeat was not running before the call")
			}
			switch method {
			case "close":
				ch.Close()
			case "suspend":
				testwait.Recv(t, ch.Suspend())
			case "beginClose":
				ch.BeginClose()
			}
			k.waitStopped(t, 0)
			if got := c.at(0).pings.Load(); got != 0 {
				t.Fatalf("pinged %d times after %s", got, method)
			}
			if c.count() != 1 {
				t.Fatalf("reconnected after %s", method)
			}
		})
	}
}

// TS: "cleans up a dropped socket on close / error"
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > cleans up a dropped socket on %s
func TestPortcarryharKeepAliveStopsOnDrop(t *testing.T) {
	for _, event := range []string{"close", "error"} {
		t.Run(event, func(t *testing.T) {
			ch, c, k := portcarryharChannel(t, portcarryharTick, nil)
			mustOpen(t, ch)
			first := c.at(0)
			if event == "close" {
				first.drop()
			} else {
				first.dropWithError(errors.New("socket error"))
			}
			waitFor(t, portcarryharHang, func() bool { return c.count() == 2 && k.count() == 2 })
			k.waitStopped(t, 0)
			k.fire(t, 1)
			if got := c.at(1).pings.Load(); got != 1 {
				t.Fatalf("pings on the new socket = %d, want 1", got)
			}
			if first.pings.Load() != 0 {
				t.Fatalf("the dropped socket was pinged %d times", first.pings.Load())
			}
		})
	}
}

// TS: "reconnects if sending a ping throws"
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > reconnects if sending a ping throws
func TestPortcarryharKeepAlivePingErrorReconnects(t *testing.T) {
	ch, c, k := portcarryharChannel(t, portcarryharTick, nil)
	mustOpen(t, ch)
	first := c.at(0)
	e := errors.New("socket error")
	first.pingErr.Store(&e)
	k.fire(t, 0)
	if !first.isClosed() {
		t.Fatal("the socket whose ping failed was not closed")
	}
	waitFor(t, portcarryharHang, func() bool { return c.count() == 2 })
}

// TS: "does not ping sockets that are no longer open" (a conn that reports
// itself closed is skipped; the reader reports the drop).
type portcarryharClosedHB struct {
	*portcarryharHBConn
}

func (c *portcarryharClosedHB) isOpen() bool { return false }
func (c *portcarryharClosedHB) markClosed()  {}

// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > does not ping sockets that are no longer open
func TestPortcarryharKeepAliveSkipsClosedConn(t *testing.T) {
	hc := &portcarryharClosedHB{&portcarryharHBConn{fakeConn: newFakeConn()}}
	ch := NewChannel(ChannelOptions{
		Connect:   func(context.Context) (Conn, error) { return hc, nil },
		Decode:    decodeFake,
		KeepAlive: portcarryharTick,
	})
	k := newPortcarryharTicks()
	k.install(ch)
	t.Cleanup(ch.Close)
	mustOpen(t, ch)
	for i := 0; i < 6; i++ {
		k.fire(t, 0)
	}
	if hc.pings.Load() != 0 || hc.isClosed() {
		t.Fatal("a closed socket was pinged or terminated")
	}
}

// The default interval is TS's 20 seconds.
// TS: packages/harness/src/utils/sandbox-channel-keepalive.test.ts :: SandboxChannel keepalive > pings every 20 seconds by default
func TestPortcarryharKeepAliveDefault(t *testing.T) {
	if DefaultKeepAlive != 20*time.Second {
		t.Fatalf("DefaultKeepAlive = %v", DefaultKeepAlive)
	}
	if got := NewChannel(ChannelOptions{}).keepAlive; got != DefaultKeepAlive {
		t.Fatalf("zero KeepAlive = %v, want the default", got)
	}
	if got := NewChannel(ChannelOptions{KeepAlive: -1}).keepAlive; got > 0 {
		t.Fatalf("negative KeepAlive = %v, want disabled", got)
	}
}

// The real WebSocket Conn sends a ping that the peer answers, and the pong
// reaches BytesRead (the heartbeat's sign of life).
func TestPortcarryharWSConnPingPongCountsBytes(t *testing.T) {
	srv := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		for {
			if _, _, err := wsutil.ReceiveMessage(ws); err != nil { // answers pings
				return
			}
		}
	}))
	defer srv.Close()
	conn, err := Dial(context.Background(), harness.PortEndpoint{URL: "ws" + strings.TrimPrefix(srv.URL, "http")}, DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	hb, ok := conn.(heartbeatConn)
	if !ok {
		t.Fatal("wsConn is not a heartbeatConn")
	}
	go func() { _, _ = conn.Receive() }() // reads the pong
	before := hb.BytesRead()
	if err := hb.Ping(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool { return hb.BytesRead() > before })
}
