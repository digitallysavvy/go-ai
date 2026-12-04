package telemetry

import "testing"

// Cost of the helper goroutine behind callCaller (one per redaction root call
// and per caller integration call, not per value).
func BenchmarkR119callCaller(b *testing.B) {
	b.ReportAllocs()
	x := 0
	for i := 0; i < b.N; i++ {
		callCaller(func() { x++ })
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
