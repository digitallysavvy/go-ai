package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The reconnect.integration.test.ts cases that need no bridge process. TS runs
// the real SandboxChannel against runBridge through a TCP proxy; here the
// channel runs against in-memory connections, with the heartbeat ticks
// delivered by the test (portcarryharTicks), so nothing waits on a clock. The
// frames are the ones decodeFake knows: a text-delta stands for the host
// tool call.

func tsPortH4SentTypes(c *fakeConn) []string {
	var types []string
	for _, s := range c.Sent() {
		var f struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(s), &f) == nil {
			types = append(types, f.Type)
		}
	}
	return types
}

func tsPortH4Count(types []string, want string) int {
	n := 0
	for _, t := range types {
		if t == want {
			n++
		}
	}
	return n
}

// TS: packages/harness/src/bridge/reconnect.integration.test.ts :: SandboxChannel ↔ runBridge reconnect > handles a silent bridge behind an %s TCP proxy
func TestTSPortH4SilentBridgeBehindTCPProxy(t *testing.T) {
	// idle: the proxy drops a connection that carries no traffic for 300 ms and
	// refuses the reconnect. The channel pings every 50 ms, so the connection
	// never idles: every tick sends a ping and the pong keeps it, one
	// connection, no debug event, no close, and the turn finishes.
	t.Run("idle", func(t *testing.T) {
		var dmu sync.Mutex
		var debug []string
		ch, c, k := portcarryharChannel(t, portcarryharTick, func(e ChannelDebugEvent) {
			dmu.Lock()
			debug = append(debug, e.Event)
			dmu.Unlock()
		})
		var started, finishes atomic.Int32
		ch.On("text-delta", func(Event) { started.Add(1) })
		ch.On("finish", func(Event) { finishes.Add(1) })
		var closeReason atomic.Pointer[string]
		ch.OnClose(func(_ int, reason string) { closeReason.Store(&reason) })
		mustOpen(t, ch)
		first := c.at(0)
		if err := ch.Send(AbortCommand{}); err != nil {
			t.Fatal(err)
		}
		first.deliver(map[string]any{"type": "text-delta", "id": "m", "delta": "started"}, 1)
		waitFor(t, portcarryharHang, func() bool { return started.Load() == 1 })
		for i := 1; i <= 15; i++ { // the 750 ms of the TS test, in 50 ms heartbeats
			k.fire(t, 0)
			if got := first.pings.Load(); got != int32(i) {
				t.Fatalf("pings after tick %d = %d, want one per tick", i, got)
			}
			first.bytes.Add(2) // the pong
		}
		first.deliver(map[string]any{"type": "finish"}, 2)
		waitFor(t, portcarryharHang, func() bool { return finishes.Load() == 1 })
		if c.count() != 1 || first.isClosed() {
			t.Errorf("connections = %d, closed = %v, want one open connection", c.count(), first.isClosed())
		}
		dmu.Lock()
		defer dmu.Unlock()
		if len(debug) != 0 {
			t.Errorf("debug events = %v, want none", debug)
		}
		if r := closeReason.Load(); r != nil {
			t.Errorf("close reason = %q, want no close", *r)
		}
	})
	// blackhole: the proxy swallows everything and refuses new connections.
	// The silent socket is terminated after two unanswered pings and the
	// reconnect fails.
	t.Run("blackhole", func(t *testing.T) {
		var attempts atomic.Int32
		first := &portcarryharHBConn{fakeConn: newFakeConn()}
		var dmu sync.Mutex
		var debug []string
		ch := NewChannel(ChannelOptions{
			Connect: func(context.Context) (Conn, error) {
				if attempts.Add(1) == 1 {
					return first, nil
				}
				return nil, errors.New("connection refused")
			},
			Decode:    decodeFake,
			KeepAlive: portcarryharTick,
			Reconnect: ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond, MaxElapsed: 100 * time.Millisecond},
			OnDebug: func(e ChannelDebugEvent) {
				dmu.Lock()
				debug = append(debug, e.Event)
				dmu.Unlock()
			},
		})
		k := newPortcarryharTicks()
		k.install(ch)
		t.Cleanup(ch.Close)
		var started atomic.Int32
		ch.On("text-delta", func(Event) { started.Add(1) })
		closes := make(chan string, 4)
		ch.OnClose(func(_ int, reason string) { closes <- reason })
		mustOpen(t, ch)
		first.deliver(map[string]any{"type": "text-delta", "id": "m", "delta": "started"}, 1)
		waitFor(t, portcarryharHang, func() bool { return started.Load() == 1 })
		k.fire(t, 0)
		k.fire(t, 0)
		k.fire(t, 0)
		select {
		case reason := <-closes:
			if reason != "reconnect failed" {
				t.Errorf("close reason = %q, want %q", reason, "reconnect failed")
			}
		case <-time.After(portcarryharHang):
			t.Fatal("watchdog: the channel did not close")
		}
		if !ch.IsClosed() {
			t.Error("channel is not closed")
		}
		waitFor(t, portcarryharHang, func() bool {
			dmu.Lock()
			defer dmu.Unlock()
			return len(debug) > 0 && debug[len(debug)-1] == DebugReconnectFailed
		})
		dmu.Lock()
		defer dmu.Unlock()
		hasAttempt := false
		for _, e := range debug {
			hasAttempt = hasAttempt || e == DebugReconnectAttempt
		}
		if !hasAttempt {
			t.Errorf("debug events = %v, want a reconnect-attempt", debug)
		}
		if attempts.Load() < 2 {
			t.Errorf("connections = %d, want more than one", attempts.Load())
		}
	})
}

// gatedConnector hands out fakeConns; from the second connection on, Connect
// waits for release.
type tsPortH4Gated struct {
	connector
	gate chan struct{}
}

func (g *tsPortH4Gated) connect(ctx context.Context) (Conn, error) {
	g.mu.Lock()
	n := len(g.conns)
	g.mu.Unlock()
	if n >= 1 {
		select {
		case <-g.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.connector.connect(ctx)
}

// TS: packages/harness/src/bridge/reconnect.integration.test.ts :: SandboxChannel ↔ runBridge reconnect > delivers a host tool result completed %s
func TestTSPortH4HostToolResultAcrossReconnect(t *testing.T) {
	for _, timing := range []string{"before-close-event", "remote-fin", "after-detected-close", "after-reconnect"} {
		t.Run(timing, func(t *testing.T) {
			g := &tsPortH4Gated{gate: make(chan struct{})}
			var dmu sync.Mutex
			var debug []string
			has := func(ev string) bool {
				dmu.Lock()
				defer dmu.Unlock()
				for _, e := range debug {
					if e == ev {
						return true
					}
				}
				return false
			}
			ch := NewChannel(ChannelOptions{
				Connect:   g.connect,
				Decode:    decodeFake,
				Reconnect: ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond, MaxElapsed: 30 * time.Second},
				OnDebug: func(e ChannelDebugEvent) {
					dmu.Lock()
					debug = append(debug, e.Event)
					dmu.Unlock()
				},
			})
			t.Cleanup(ch.Close)
			var callSeen, finishes atomic.Int32
			var closedCode atomic.Pointer[int]
			ch.OnClose(func(code int, _ string) { closedCode.Store(&code) })
			ch.On("text-delta", func(Event) { callSeen.Add(1) })
			ch.On("finish", func(Event) { finishes.Add(1) })
			mustOpen(t, ch)
			first := g.current()
			if err := ch.Send(AbortCommand{}); err != nil {
				t.Fatal(err)
			}
			first.deliver(map[string]any{"type": "text-delta", "id": "m", "delta": "host-1"}, 1)
			waitFor(t, portcarryharHang, func() bool { return callSeen.Load() == 1 })

			var sendErr error
			sendResult := func() {
				sendErr = ch.Send(ToolResultCommand{ToolCallID: "host-1", Output: 42})
			}
			switch timing {
			case "before-close-event", "remote-fin":
				// The socket is closing but its close was not seen: a write fails.
				first.onSend = func([]byte) error { return errors.New("socket is closing") }
				sendResult()
				if timing == "remote-fin" {
					first.drop(1005)
				} else {
					first.drop()
				}
				waitFor(t, portcarryharHang, func() bool { return has(DebugReconnectAttempt) })
			case "after-detected-close":
				first.drop()
				waitFor(t, portcarryharHang, func() bool { return has(DebugReconnectAttempt) })
				sendResult()
			case "after-reconnect":
				first.drop()
				waitFor(t, portcarryharHang, func() bool { return has(DebugReconnectAttempt) })
			}
			close(g.gate)
			waitFor(t, portcarryharHang, func() bool { return has(DebugReconnected) })
			if timing == "after-reconnect" {
				sendResult()
			}
			second := g.current()
			waitFor(t, portcarryharHang, func() bool { return tsPortH4Count(tsPortH4SentTypes(second), "tool-result") >= 1 })
			second.deliver(map[string]any{"type": "finish"}, 2)
			waitFor(t, portcarryharHang, func() bool { return finishes.Load() == 1 })

			if sendErr != nil {
				t.Errorf("send error = %v, want none", sendErr)
			}
			if n := tsPortH4Count(tsPortH4SentTypes(second), "tool-result"); n != 1 {
				t.Errorf("tool-result frames on the replacement connection = %d, want exactly 1 (%v)", n, tsPortH4SentTypes(second))
			}
			if n := tsPortH4Count(tsPortH4SentTypes(first), "tool-result"); n != 0 {
				t.Errorf("tool-result frames written to the dropped connection = %d, want 0", n)
			}
			if g.count() != 2 {
				t.Errorf("connections = %d, want 2", g.count())
			}
			if c := closedCode.Load(); c != nil {
				t.Errorf("close code = %d, want the transient drop never surfaced as a close", *c)
			}
			ch.Close()
			select {
			case <-ch.Done():
			case <-time.After(portcarryharHang):
				t.Fatal("watchdog: the channel did not close")
			}
			if err := ch.Send(ToolResultCommand{ToolCallID: "host-1", Output: 42}); err == nil || !strings.Contains(err.Error(), "closed") {
				t.Errorf("send after close = %v, want an error naming the closed channel", err)
			}
		})
	}
}
