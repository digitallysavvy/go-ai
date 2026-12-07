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
