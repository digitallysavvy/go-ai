package chanseam_test

import (
	"slices"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

func TestHookLifecycle(t *testing.T) {
	var hook chanseam.Hook[func(string) string]
	if hook.Get() != nil {
		t.Fatal("zero-value hook returned a callback")
	}
	hook.Clear()
	hook.Set(func(reason string) string { return "first " + reason })
	first := hook.Get()
	if first == nil || first("send") != "first send" {
		t.Fatal("Get did not return the installed callback")
	}
	hook.Set(func(reason string) string { return "second " + reason })
	second := hook.Get()
	if second == nil || second("send") != "second send" {
		t.Fatal("Set did not replace the callback")
	}
	hook.Set(nil)
	if hook.Get() != nil {
		t.Fatal("Set(nil) returned a callback")
	}
	hook.Set(second)
	hook.Clear()
	hook.Clear()
	if hook.Get() != nil {
		t.Fatal("Clear left a callback installed")
	}
	if first("send") != "first send" || second("send") != "second send" {
		t.Fatal("updating the hook changed callbacks already obtained by readers")
	}
}

func TestHookConcurrentUpdates(t *testing.T) {
	type value [4]uint64
	var hook chanseam.Hook[value]
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			<-start
			for range 1000 {
				got := hook.Get()
				if got != (value{got[0], got[0], got[0], got[0]}) {
					t.Errorf("Get observed a partially published value %v", got)
					return
				}
			}
		})
	}
	close(start)
	for i := uint64(1); i <= 1000; i++ {
		hook.Set(value{i, i, i, i})
		hook.Clear()
	}
	workers.Wait()
	if got := hook.Get(); got != (value{}) {
		t.Fatalf("cleared hook returned %v, want the zero value", got)
	}
}

func TestWriteInfoAcrossReconnect(t *testing.T) {
	mem := bridgetest.NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mem.Connect, KeepAlive: -1})
	t.Cleanup(ch.Close)
	if got := chanseam.ConnectionGeneration(ch); got != 0 {
		t.Fatalf("generation before Open = %d, want 0", got)
	}
	queued := make(chan chanseam.WriteInfo, 4)
	reportQueued := func(info chanseam.WriteInfo) { queued <- info }
	if err := chanseam.SendWithWriteInfo(ch, bridge.AbortCommand{}, reportQueued); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-queued:
		if got != (chanseam.WriteInfo{Queued: true}) {
			t.Fatalf("disconnected write reported %+v, want queued with generation zero", got)
		}
	default:
		t.Fatal("disconnected write did not report before SendWithWriteInfo returned")
	}
	if err := ch.Open(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := chanseam.ConnectionGeneration(ch); got != 1 {
		t.Fatalf("generation after Open = %d, want 1", got)
	}
	var direct []chanseam.WriteInfo
	if err := chanseam.SendWithWriteInfo(ch, bridge.StopCommand{}, func(info chanseam.WriteInfo) {
		direct = append(direct, info)
	}); err != nil {
		t.Fatal(err)
	}
	if want := []chanseam.WriteInfo{{Generation: 1}}; !slices.Equal(direct, want) {
		t.Fatalf("direct write reported %+v, want %+v", direct, want)
	}
	mem.Drop(1006, "test disconnect")
	if got, ok := testwait.Recv(t, queued); !ok || got != (chanseam.WriteInfo{Generation: 2}) {
		t.Fatalf("flushed write reported %+v (received %t), want generation 2", got, ok)
	}
	if got := chanseam.ConnectionGeneration(ch); got != 2 {
		t.Fatalf("generation after reconnect = %d, want 2", got)
	}
	if got, want := mem.Sent(), []string{"stop", "resume", "abort"}; !slices.Equal(got, want) {
		t.Fatalf("frames received = %v, want %v", got, want)
	}
	ch.Close()
	if !testwait.Wait(t, ch.Done()) {
		return
	}
	closedCalls := 0
	if err := chanseam.SendWithWriteInfo(ch, bridge.AbortCommand{}, func(chanseam.WriteInfo) {
		closedCalls++
	}); err == nil || closedCalls != 0 {
		t.Fatalf("closed write returned %v and called its callback %d times, want an error and no callback", err, closedCalls)
	}
	select {
	case extra := <-queued:
		t.Fatalf("queued write received an extra report %+v", extra)
	default:
	}
}
