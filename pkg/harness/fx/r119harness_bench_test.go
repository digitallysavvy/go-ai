package fx

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// BenchmarkR119harnessDeliverPart measures the fx Emit path: one part handed to
// the caller's Emit by the turn's dispatcher (round 119 cost measurement).
func BenchmarkR119harnessDeliverPart(b *testing.B) {
	a := &activeTurn{s: &libfxSession{}}
	n := 0
	target := func(harness.StreamPart) { n++ }
	part := &harness.TextDeltaPart{ID: "t", Delta: "x"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.deliverPart(target, part)
	}
	_ = n
}
