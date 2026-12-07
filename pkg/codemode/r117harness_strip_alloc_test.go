package codemode

import (
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

func r117hStripCorpus(n int) string {
	unit := "const a: number = 1;\nfunction f<T>(x: T, y?: string): T { return x as T; }\ninterface I { a: string; b?: number }\n" +
		"let s = `t ${a + 1}`; // note\nfor (let i = 0; i < 10; i++) { s += i; }\nconst re = /ab+c/g; class C { private x!: number; m(a: number): void {} }\n"
	return strings.Repeat(unit, n/len(unit))
}

func TestR117harnessStripAllocPerByte(t *testing.T) {
	src := r117hStripCorpus(1 << 20)
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	out, err := stripTypeScriptAnnotations(src)
	runtime.ReadMemStats(&m1)
	per := float64(m1.TotalAlloc-m0.TotalAlloc) / float64(len(src))
	// 237 bytes (and 0.66 allocations) per input byte before round 117; now
	// about 89 and 0.05. The bound leaves room for the race detector.
	bound := 130.0
	if perfgate.RaceEnabled {
		bound *= 2
	}
	if err != nil || per > bound || float64(m1.Mallocs-m0.Mallocs) > 0.2*float64(len(src)) {
		t.Errorf("stripper allocated %.1f bytes and %d allocations for %d input bytes (bound %.0f bytes per byte), err=%v", per, m1.Mallocs-m0.Mallocs, len(src), bound, err)
	}
	t.Logf("input %d bytes, output %d bytes, err=%v: allocated %d bytes (%.1f per input byte), %d allocs", len(src), len(out), err, m1.TotalAlloc-m0.TotalAlloc, float64(m1.TotalAlloc-m0.TotalAlloc)/float64(len(src)), m1.Mallocs-m0.Mallocs)
}

func BenchmarkR117harnessStrip(b *testing.B) {
	src := r117hStripCorpus(1 << 20)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = stripTypeScriptAnnotations(src)
	}
}
