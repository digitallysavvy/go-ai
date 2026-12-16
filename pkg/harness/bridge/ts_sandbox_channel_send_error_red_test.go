//go:build tsportred

// RED port (finding, medium-low, needs a ruling): Go's Channel treats a failed
// write on an open socket as a lost connection: the frame is queued, the
// socket is closed and the reconnect replays it, so SendWithOptions returns
// nil. TS rethrows the synchronous send error to the caller and never calls
// onSent. Changing it removes the replay hardening, so it is not changed here.

package bridge

import (
	"errors"
	"sync/atomic"
	"testing"
)

// TS: packages/harness/src/utils/sandbox-channel.test.ts :: SandboxChannel > propagates synchronous send errors on an open socket
func TestTSSandboxChannelPropagatesSynchronousSendErrorsOnAnOpenSocket(t *testing.T) {
	c := newConnector()
	ch := newTestChannel(t, c, nil)
	mustOpen(t, ch)
	sendErr := errors.New("send failed")
	c.current().onSend = func([]byte) error { return sendErr }
	var onSent atomic.Int32
	err := ch.SendWithOptions(AbortCommand{}, SendOptions{OnSent: func() { onSent.Add(1) }})
	if !errors.Is(err, sendErr) {
		t.Fatalf("SendWithOptions = %v, want the send error", err)
	}
	flush()
	if n := onSent.Load(); n != 0 {
		t.Fatalf("OnSent ran %d times, want 0", n)
	}
}
