package bridge

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// A Conn whose Send fails and whose Close panics: the failed socket is closed
// after sendMu is released, so the Close fault reaches OnBridgeError without the
// send lock held. An OnBridgeError that sends must not deadlock.
type r124closePanicConn struct{ *fakeConn }

func (c *r124closePanicConn) Close() error { panic("Conn.Close boom") }

func TestR124ConnCloseFaultIsReportedAfterTheSendLock(t *testing.T) {
	var ch *Channel
	var once atomic.Bool
	reported := make(chan struct{})
	ch = NewChannel(ChannelOptions{
		Connect: func(ctx context.Context) (Conn, error) {
			fc := newFakeConn()
			fc.onSend = func([]byte) error { return errors.New("write failed") }
			return &r124closePanicConn{fakeConn: fc}, nil
		},
		Decode: decodeFake, Reconnect: testReconnect(), KeepAlive: -1,
		OnBridgeError: func(*harness.ErrorPart) {
			if once.CompareAndSwap(false, true) {
				close(reported)
				_ = ch.Send(AbortCommand{})
			}
		},
	})
	t.Cleanup(ch.Close)
	mustOpen(t, ch)
	done := make(chan struct{})
	go func() { defer close(done); _ = ch.Send(ResumeCommand{LastSeenEventID: 1}) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		rep := false
		select {
		case <-reported:
			rep = true
		default:
		}
		t.Fatalf("Send did not return (Conn.Close fault reported to OnBridgeError=%v while sendMu was held; the callback's Send waits on it)", rep)
	}
}
