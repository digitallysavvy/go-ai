package bridge

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TS "does not let a backoff delay extend the reconnect deadline": a 100 ms
// backoff with a 20 ms budget still closes with 1006 at the deadline.
// TS: packages/harness/src/utils/sandbox-channel.test.ts :: SandboxChannel > does not let a backoff delay extend the reconnect deadline
func TestR89carryBackoffDoesNotExtendDeadline(t *testing.T) {
	first := newFakeConn()
	var calls atomic.Int32
	ch := NewChannel(ChannelOptions{
		Connect: func(context.Context) (Conn, error) {
			if calls.Add(1) == 1 {
				return first, nil
			}
			return nil, errors.New("connect refused")
		},
		Decode:    decodeFake,
		Reconnect: ReconnectOptions{MaxElapsed: 20 * time.Millisecond, InitialDelay: time.Hour, MaxDelay: time.Hour},
	})
	t.Cleanup(ch.Close)
	mustOpen(t, ch)
	var mu sync.Mutex
	var closes []int
	ch.OnClose(func(code int, _ string) { mu.Lock(); closes = append(closes, code); mu.Unlock() })
	// The backoff delay is an hour: a delay that extended the 20 ms deadline
	// would never close the channel inside this generous net.
	first.drop()
	waitFor(t, 30*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return fmt.Sprint(closes) == "[1006]"
	})
	if calls.Load() < 2 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

// TS "closes a socket that resolves after the reconnect attempt is
// aborted".
// TS: packages/harness/src/utils/sandbox-channel.test.ts :: SandboxChannel > closes a socket that resolves after the reconnect attempt is aborted
func TestR89carryLateReconnectSocketClosed(t *testing.T) {
	first, late := newFakeConn(), newFakeConn()
	release := make(chan struct{})
	var calls atomic.Int32
	ch := NewChannel(ChannelOptions{
		Connect: func(context.Context) (Conn, error) {
			if calls.Add(1) == 1 {
				return first, nil
			}
			testwait.Recv(t, release)
			return late, nil
		},
		Decode:    decodeFake,
		Reconnect: ReconnectOptions{MaxElapsed: 20 * time.Millisecond, InitialDelay: time.Millisecond, MaxDelay: time.Millisecond},
	})
	t.Cleanup(ch.Close)
	mustOpen(t, ch)
	first.drop()
	waitFor(t, 200*time.Millisecond, func() bool { return ch.IsClosed() })
	close(release)
	waitFor(t, time.Second, func() bool {
		select {
		case <-late.closed:
			return true
		default:
			return false
		}
	})
}
