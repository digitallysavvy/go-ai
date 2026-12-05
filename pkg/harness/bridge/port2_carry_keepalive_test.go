package bridge

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TS sandbox-channel-keepalive.test.ts 'closes after the reconnect budget
// expires for a dead peer': the first socket never answers, the replacement
// connections fail, so the channel gives up with 1006 'reconnect failed',
// reports reconnect-failed last, and leaves no heartbeat running.
func TestPort2carryKeepAliveDeadPeerClosesAfterReconnectBudget(t *testing.T) {
	var attempts atomic.Int32
	first := &portcarryharHBConn{fakeConn: newFakeConn()}
	var mu sync.Mutex
	var events []string
	ch := NewChannel(ChannelOptions{
		Connect: func(context.Context) (Conn, error) {
			if attempts.Add(1) == 1 {
				return first, nil
			}
			return nil, errors.New("peer unavailable")
		},
		Decode:    decodeFake,
		KeepAlive: portcarryharTick,
		Reconnect: ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: 100 * time.Millisecond},
		OnDebug: func(e ChannelDebugEvent) {
			mu.Lock()
			events = append(events, e.Event)
			mu.Unlock()
		},
	})
	k := newPortcarryharTicks()
	k.install(ch)
	t.Cleanup(ch.Close)
	type closed struct {
		code   int
		reason string
	}
	closes := make(chan closed, 4)
	ch.OnClose(func(code int, reason string) { closes <- closed{code, reason} })
	mustOpen(t, ch)
	k.fire(t, 0)
	k.fire(t, 0)
	k.fire(t, 0) // two pings unanswered: the silent socket is terminated

	select {
	case c := <-closes:
		if c.code != 1006 || c.reason != "reconnect failed" {
			t.Fatalf("close = %+v, want 1006 'reconnect failed'", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the channel did not close")
	}
	if !ch.IsClosed() {
		t.Fatal("the channel is not closed")
	}
	if !first.isClosed() {
		t.Fatal("the silent socket was not terminated")
	}
	if got := first.pings.Load(); got != 2 {
		t.Fatalf("pings on the dead socket = %d, want 2", got)
	}
	k.waitStopped(t, 0) // the heartbeat of the dead socket is over
	if got := first.pings.Load(); got != 2 {
		t.Fatalf("pings after the channel closed = %d, want 2 (heartbeat still running)", got)
	}
	select {
	case c := <-closes:
		t.Fatalf("second close notification %+v, want exactly one", c)
	default:
	}
	// failReconnect runs the close handlers (finalizeClose) before it emits
	// the reconnect-failed debug event, so the event can land just after the
	// close notification: wait for it (the bound only tells "never").
	last := func() (string, []string) {
		mu.Lock()
		defer mu.Unlock()
		if len(events) == 0 {
			return "", nil
		}
		return events[len(events)-1], append([]string(nil), events...)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		ev, all := last()
		if ev == DebugReconnectFailed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("debug events = %v, want reconnect-failed last", all)
		}
	}
}
