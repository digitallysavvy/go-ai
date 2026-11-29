package streaming

import (
	"runtime"
	"strings"
	"testing"
)

// A stream of empty data lines costs a unit of the limit each, so it must not
// cost much more than a byte each in memory: 1M empty lines held 16 MiB of
// slice headers (twice that while the slice grew) before the lines were
// joined as they arrive.
func TestR101sseEmptyDataLinesHoldOneByteEach(t *testing.T) {
	const lines = 1 << 20
	in := strings.Repeat("data:\n", lines) + "\n"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	e, err := NewSSEParser(strings.NewReader(in)).Next()
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("\n", lines-1); e.Data != want {
		t.Fatalf("data of %d bytes, want %d newlines", len(e.Data), lines-1)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 40<<20 {
		t.Fatalf("allocated %d MiB for %d empty data lines", alloc>>20, lines)
	}
}
