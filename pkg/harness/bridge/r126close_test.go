package bridge

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// r126countConn counts the calls of its Close (the fake's own Close is not safe
// against a second call).
type r126countConn struct {
	*fakeConn
	closes atomic.Int32
	failed atomic.Bool
	once   sync.Once
}

func (c *r126countConn) Close() error {
	c.closes.Add(1)
	c.once.Do(func() { _ = c.fakeConn.Close() }) // so its reader ends
	return nil
}

func (c *r126countConn) Send(d []byte) error {
	if c.failed.CompareAndSwap(false, true) {
		return errors.New("write failed")
	}
	return c.fakeConn.Send(d)
}

// The caller's Conn.Close is called exactly once per connection, whichever of the
// three paths that close a socket get there first or at the same time: the
// sender's close of the socket whose write failed, the reader's drop of it and
// Channel.Close. (The Conn contract does not require Close to be idempotent or
// safe against a concurrent Close.)
func TestR126ConnCloseIsCalledOncePerConnection(t *testing.T) {
	snap := gosnap.Take()
	var initial []*r126countConn
	for i := 0; i < 100; i++ {
		var mu sync.Mutex
		var conns []*r126countConn
		ch := NewChannel(ChannelOptions{
			Connect: func(context.Context) (Conn, error) {
				c := &r126countConn{fakeConn: newFakeConn()}
				mu.Lock()
				conns = append(conns, c)
				mu.Unlock()
				return c, nil
			},
			Decode: decodeFake, Reconnect: testReconnect(), KeepAlive: -1,
		})
		mustOpen(t, ch)
		mu.Lock()
		first := conns[0]
		initial = append(initial, first)
		mu.Unlock()
		var wg sync.WaitGroup
		wg.Add(3)
		start := make(chan struct{})
		go func() { defer wg.Done(); <-start; _ = ch.Send(ResumeCommand{LastSeenEventID: 1}) }() // the write fails: the sender closes the socket
		go func() { defer wg.Done(); <-start; first.drop() }()                                   // the reader's drop of it
		go func() { defer wg.Done(); <-start; ch.Close() }()                                     // Channel.Close
		close(start)
		wg.Wait()
		ch.Close()
		mu.Lock()
		all := append([]*r126countConn(nil), conns...)
		mu.Unlock()
		for n, c := range all {
			if got := c.closes.Load(); got > 1 {
				t.Fatalf("iteration %d: connection %d was closed %d times", i, n, got)
			}
		}
	}
	snap.Settled(t)
	for i, c := range initial {
		if got := c.closes.Load(); got != 1 {
			t.Fatalf("iteration %d: initial connection was closed %d times, want 1", i, got)
		}
	}
}

// drop ends the reader as a network drop does, sharing the once of Close (the
// fake's own channel may be closed only once).
func (c *r126countConn) drop() {
	c.once.Do(func() { c.fakeConn.drop() })
}
