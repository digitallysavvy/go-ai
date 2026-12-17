package bridge

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Pin of a documented difference (owner ruling 2026-12-17, migration entry 42).
// TS SandboxChannel rethrows the synchronous send error of an open socket to
// the caller and never calls onSent. Go keeps queue, reconnect and replay: a
// failed write on an open socket counts as a lost connection, the frame is
// queued, the socket is closed and the reconnect sends the frame again, so
// SendWithOptions returns nil.
func TestChannelFailedSendOnAnOpenSocketIsQueuedAndReplayed(t *testing.T) {
	c := newConnector()
	ch := newTestChannel(t, c, nil)
	mustOpen(t, ch)
	first := c.current()
	first.onSend = func([]byte) error { return errors.New("send failed") }
	var onSent atomic.Int32
	if err := ch.SendWithOptions(AbortCommand{}, SendOptions{OnSent: func() { onSent.Add(1) }}); err != nil {
		t.Fatalf("SendWithOptions = %v, want nil (the frame is queued for the reconnect)", err)
	}
	waitFor(t, 2*time.Second, func() bool { return c.count() == 2 })
	second := c.current()
	waitFor(t, 2*time.Second, func() bool {
		second.sentMu.Lock()
		defer second.sentMu.Unlock()
		for _, s := range second.sent {
			if strings.Contains(s, "abort") {
				return true
			}
		}
		return false
	})
	first.sentMu.Lock()
	defer first.sentMu.Unlock()
	if len(first.sent) != 0 {
		t.Fatalf("the failed socket recorded %v", first.sent)
	}
}
