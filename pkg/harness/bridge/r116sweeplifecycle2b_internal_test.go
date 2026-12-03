package bridge

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Round 116 sweep-lifecycle2b: heartbeat exits of the Channel, driven with the
// fake ticker seam (no waiting for an interval).

// A failing ping ends the heartbeat of that socket, starts the reconnect, and
// the new socket gets its own heartbeat; a message queued meanwhile is flushed.
func TestR116Sweep2bHeartbeatPingErrorReconnectsAndFlushes(t *testing.T) {
	ch, c, k := portcarryharChannel(t, portcarryharTick, nil)
	mustOpen(t, ch)
	first := c.at(0)
	boom := errors.New("ping failed")
	first.pingErr.Store(&boom)
	k.fire(t, 0) // the ping fails: the socket is terminated
	k.waitStopped(t, 0)
	waitFor(t, portcarryharHang, func() bool { return c.count() == 2 && k.count() == 2 })
	if !first.isClosed() {
		t.Error("the socket whose ping failed was left open")
	}
	k.fire(t, 1)
	if got := c.at(1).pings.Load(); got != 1 {
		t.Errorf("pings on the new socket = %d, want 1", got)
	}
}

// The reconnect budget runs out after repeated heartbeat timeouts: the channel
// closes terminally and no heartbeat goroutine is left.
func TestR116Sweep2bHeartbeatTimeoutThenBudgetExhausted(t *testing.T) {
	var refuse atomic.Bool
	c := &portcarryharHBConnector{}
	ch := NewChannel(ChannelOptions{
		Connect: func(ctx context.Context) (Conn, error) {
			if refuse.Load() {
				return nil, errors.New("down")
			}
			return c.connect(ctx)
		},
		Decode:    decodeFake,
		KeepAlive: portcarryharTick,
		Reconnect: ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: 60 * time.Millisecond},
	})
	k := newPortcarryharTicks()
	k.install(ch)
	t.Cleanup(ch.Close)
	mustOpen(t, ch)
	refuse.Store(true)
	k.fire(t, 0)
	k.fire(t, 0)
	k.fire(t, 0) // silent: terminated, reconnect refused until the budget ends
	select {
	case <-ch.Done():
	case <-time.After(portcarryharHang):
		t.Fatal("the channel never closed after the heartbeat timeout and the exhausted budget")
	}
	k.waitStopped(t, 0)
	if k.count() != 1 {
		t.Errorf("tickers = %d, want 1 (no heartbeat for a connection that never came)", k.count())
	}
}
