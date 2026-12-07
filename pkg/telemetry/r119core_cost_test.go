package telemetry

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// Cost of the helper goroutine behind guard.CallIsolated (one per redaction root call
// and per caller integration call, not per value).
func BenchmarkR119callCaller(b *testing.B) {
	b.ReportAllocs()
	x := 0
	for i := 0; i < b.N; i++ {
		_ = guard.CallIsolated(context.Background(), "t", func() { x++ }, nil)
	}
}

func BenchmarkR119callCallerInline(b *testing.B) {
	b.ReportAllocs()
	x := 0
	for i := 0; i < b.N; i++ {
		func() {
			defer func() { _ = recover() }()
			x++
		}()
	}
}
