package guarded

import "testing"

// Cost of one guarded caller call (a tool, a lifecycle callback, ToModelOutput:
// per tool call or per step, not per token; round 119).
func BenchmarkR119harnessRunCaller(b *testing.B) {
	n := 0
	b.Run("direct", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			n++
		}
	})
	b.Run("RunCaller", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = RunCaller("x", func() (int, error) { n++; return n, nil })
		}
	})
	_ = n
}
