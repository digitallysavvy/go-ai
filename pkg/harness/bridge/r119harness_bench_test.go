package bridge

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Cost of the caller-callback guard per Emit part (round 119): direct call (the
// a774400df form), the round-118 goroutine-per-part ForwardEmit, and the
// round-119 Delivery worker.
func BenchmarkR119harnessEmitPath(b *testing.B) {
	part := &harness.TextDeltaPart{ID: "t", Delta: "x"}
	n := 0
	emit := func(harness.StreamPart) { n++ }
	ch := NewChannel(ChannelOptions{})
	b.Run("direct", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			emit(part)
		}
	})
	b.Run("forwardEmit-goroutine", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			ch.ForwardEmit(emit, part)
		}
	})
	b.Run("delivery-worker", func(b *testing.B) {
		d := NewDelivery(ch)
		defer d.Seal(func() {})
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			d.Part(emit, part)
		}
	})
	_ = n
}
