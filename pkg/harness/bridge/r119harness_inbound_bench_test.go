package bridge_test

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// BenchmarkR119harnessInboundFrame: one text-delta frame from the bridge to a
// channel listener (decode, ordered queue, listener): the per-token path of
// every bridge adapter, before and after the round-118 guards (round 119).
func BenchmarkR119harnessInboundFrame(b *testing.B) {
	mb := bridgetest.NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		b.Fatal(err)
	}
	defer ch.Close()
	var n atomic.Int64
	got := make(chan struct{}, 1)
	var want atomic.Int64
	ch.On("text-delta", func(bridge.Event) {
		if n.Add(1) == want.Load() {
			got <- struct{}{}
		}
	})
	frame := []byte(`{"type":"text-delta","id":"t","delta":"x"}`)
	b.ReportAllocs()
	b.ResetTimer()
	want.Store(int64(b.N))
	for i := 0; i < b.N; i++ {
		mb.EmitRaw(frame)
	}
	testwait.Recv(b, got)
	b.StopTimer()
	_ = fmt.Sprint
}
