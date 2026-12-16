package bridgetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// MemBridge delivers emitted frames, records host frames by type, fails sends
// on demand, drops the connection and refuses reconnects.
func TestMemBridgeEmitSendDrop(t *testing.T) {
	mb := NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	got := make(chan struct{}, 1)
	ch.On("finish", func(bridge.Event) { got <- struct{}{} })
	mb.Emit(lcFinish())
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("emitted frame never reached the channel")
	}
	if err := ch.Send(bridge.AbortCommand{}); err != nil {
		t.Fatal(err)
	}
	if !mb.WaitSent("abort", 1, 2*time.Second) {
		t.Fatal("host frame not recorded")
	}
	mb.FailSends(func(string) error { return errors.New("write failed") })
	_ = ch.Send(bridge.AbortCommand{})
	time.Sleep(20 * time.Millisecond)
	if mb.SentCount("abort") != 1 {
		t.Fatalf("a failed send was recorded as sent: %v", mb.Sent())
	}
	mb.FailSends(nil)
	mb.RefuseConnections(errors.New("gone"))
	mb.Drop(1006, "x")
	select {
	case <-ch.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("channel did not give up after the drop with reconnects refused")
	}
}

// A dialect's reaction to a host frame (OnHostFrame) is in place before the
// frame counts as sent: a test that waits for the frame and then emits a frame
// of its own gets it after the dialect's. The hook used to run on its own
// goroutine after the frame was counted, so in the acp ctx-cancel-mid-turn
// lifecycle cell the dialect's finally-block finish for the abort could be
// emitted after the cell's own finish and after the next turn started, and end
// that turn (TestR116crharnessACPSessionLifecycle/ctx-cancel-mid-turn on CI).
// The hook below is held at its start: the abort must not count as sent yet.
func TestMemBridgeHostFrameReactionPrecedesTheSentCount(t *testing.T) {
	mb := NewMemBridge()
	conn, err := mb.Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	mb.OnHostFrame(func(ft string) {
		if ft != "abort" {
			return
		}
		close(entered)
		<-release
		mb.Emit(map[string]any{"type": "finish"})
	})
	sent := make(chan error, 1)
	go func() { sent <- conn.Send([]byte(`{"type":"abort"}`)) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the hook never ran")
	}
	if n := mb.SentCount("abort"); n != 0 {
		close(release)
		t.Fatalf("abort counted as sent (%d) while the dialect's reaction was still pending", n)
	}
	close(release)
	select {
	case err := <-sent:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Send did not return")
	}
	if !mb.WaitSent("abort", 1, 0) || mb.LastSeq() != 1 {
		t.Fatalf("after Send: abort sent %d, last seq %v; want 1 and the reaction's finish (1)", mb.SentCount("abort"), mb.LastSeq())
	}
}
