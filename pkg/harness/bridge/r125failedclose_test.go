package bridge

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// r125blockCloseConn: first Send fails; the first Close blocks on release.
type r125blockCloseConn struct {
	*fakeConn
	sends             atomic.Int32
	closing           chan struct{}
	release           chan struct{}
	closeFirst        atomic.Bool
	closedFin         atomic.Bool
	sendsWhileClosing atomic.Int32
}

func (c *r125blockCloseConn) Send(d []byte) error {
	n := c.sends.Add(1)
	select {
	case <-c.closing:
		if !c.closedFin.Load() {
			c.sendsWhileClosing.Add(1)
		}
	default:
	}
	if n == 1 {
		return errors.New("write failed")
	}
	return c.fakeConn.Send(d)
}

func (c *r125blockCloseConn) Close() error {
	if c.closeFirst.CompareAndSwap(false, true) {
		close(c.closing)
		<-c.release
		c.closedFin.Store(true)
	}
	return c.fakeConn.Close()
}

// A second sender, while the failed conn's Close is in flight (sendMu free),
// writes to the failed conn.
func TestR125SecondSenderDuringFailedClose(t *testing.T) {
	bc := &r125blockCloseConn{fakeConn: newFakeConn(), closing: make(chan struct{}), release: make(chan struct{})}
	ch := NewChannel(ChannelOptions{
		Connect: func(context.Context) (Conn, error) { return bc, nil },
		Decode:  decodeFake, Reconnect: testReconnect(), KeepAlive: -1,
	})
	t.Cleanup(func() {
		select {
		case <-bc.release:
		default:
			close(bc.release)
		}
		ch.Close()
	})
	mustOpen(t, ch)
	go func() { _ = ch.Send(ResumeCommand{LastSeenEventID: 1}) }()
	<-bc.closing // first sender is inside Close, sendMu released
	done := make(chan struct{})
	go func() { defer close(done); _ = ch.Send(AbortCommand{}) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Log("second Send blocked until Close finished (old behaviour)")
	}
	n := bc.sendsWhileClosing.Load()
	close(bc.release)
	<-done
	if n != 0 {
		t.Fatalf("a second frame was written to a socket already known failed, before its Close returned (%d writes)", n)
	}
}

// A reconnect installs a new conn while the failed conn's Close is in flight;
// the late Close must not touch the new conn.
func TestR125LateCloseDoesNotCloseNewConn(t *testing.T) {
	bc := &r125blockCloseConn{fakeConn: newFakeConn(), closing: make(chan struct{}), release: make(chan struct{})}
	var mu sync.Mutex
	var conns []*fakeConn
	var first atomic.Bool
	ch := NewChannel(ChannelOptions{
		Connect: func(context.Context) (Conn, error) {
			if first.CompareAndSwap(false, true) {
				return bc, nil
			}
			fc := newFakeConn()
			mu.Lock()
			conns = append(conns, fc)
			mu.Unlock()
			return fc, nil
		},
		Decode: decodeFake, Reconnect: testReconnect(), KeepAlive: -1,
	})
	t.Cleanup(func() {
		select {
		case <-bc.release:
		default:
			close(bc.release)
		}
		ch.Close()
	})
	mustOpen(t, ch)
	go func() { _ = ch.Send(ResumeCommand{LastSeenEventID: 1}) }()
	<-bc.closing
	bc.drop() // underlying drop: reader ends, reconnect starts
	waitFor(t, 3*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(conns) == 1 })
	close(bc.release)
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	nc := conns[0]
	mu.Unlock()
	select {
	case <-nc.closed:
		t.Fatal("the new connection was closed by the late close of the failed one")
	default:
	}
}
