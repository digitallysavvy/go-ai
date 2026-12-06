package bridge

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
)

// Item 2 (deadlock search): OnWritten runs under sendMu; a fault of it is
// reported to OnBridgeError synchronously, still under sendMu. An error
// observer that sends (an abort on error, say) deadlocks the channel.
func TestR123OnWrittenFaultIsReportedAfterTheSendLock(t *testing.T) {
	c := newConnector()
	var ch *Channel
	reported := make(chan struct{}, 1)
	ch = NewChannel(ChannelOptions{
		Connect:   c.connect,
		Decode:    decodeFake,
		Reconnect: testReconnect(),
		KeepAlive: -1,
		OnBridgeError: func(*harness.ErrorPart) {
			select {
			case reported <- struct{}{}:
			default:
			}
			_ = ch.Send(AbortCommand{})
		},
	})
	t.Cleanup(ch.Close)
	mustOpen(t, ch)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ch.SendWithOptions(ResumeCommand{LastSeenEventID: 1}, SendOptions{onWritten: func(chanseam.WriteInfo) { panic("OnWritten boom") }})
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		rep := len(reported) > 0
		t.Fatalf("DEADLOCK: SendWithOptions did not return (OnBridgeError reported=%v and called Send under sendMu)", rep)
	}
}

// Control: the same OnBridgeError with a Conn.Send panic (a Conn.Send panic).
func TestR123ConnSendFaultIsReportedAfterTheSendLock(t *testing.T) {
	var ch *Channel
	ch = NewChannel(ChannelOptions{
		Connect: func(ctx context.Context) (Conn, error) { return &r7panicConn{fakeConn: newFakeConn()}, nil },
		Decode:  decodeFake, Reconnect: testReconnect(), KeepAlive: -1,
		OnBridgeError: func(*harness.ErrorPart) { _ = ch.Send(AbortCommand{}) },
	})
	t.Cleanup(ch.Close)
	mustOpen(t, ch)
	done := make(chan struct{})
	go func() { defer close(done); _ = ch.Send(ResumeCommand{LastSeenEventID: 1}) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("DEADLOCK (a Conn.Send panic): Conn.Send panic + OnBridgeError that sends")
	}
}

type r7panicConn struct{ *fakeConn }

func (c *r7panicConn) Send([]byte) error { panic("Conn.Send boom") }
