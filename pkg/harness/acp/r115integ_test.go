package acp

import (
	"runtime"
	"strings"
	"testing"
)

// Round 115 integrator: CreateACP's copy of the caller's settings must keep
// prefix windows a[:1] .. a[:n] of one array as one copied backing array:
// linear memory, and rejectCyclicSettings (whose budget treats the windows of
// one array as one container) must reach the same verdict on the copy as on
// the caller's value.
func TestR115integCloneKeepsPrefixWindowsShared(t *testing.T) {
	const n = 4000
	a := make([]any, n)
	for i := range a {
		a[i] = i
	}
	windows := make([]any, n)
	for i := range windows {
		windows[i] = a[:i+1]
	}
	orig := Settings{MCPServers: map[string]any{"s": windows}}
	if err := rejectCyclicSettings(orig); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("caller's prefix windows (%d values): err = %v, want too large", n*(n+1)/2, err)
	}

	copied := orig
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := cloneCallerSettings(&copied); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	// n windows of one n-element array: one backing (16 B per element) plus n
	// slice headers in interfaces. The per-window copy cost n^2/2 x 16 B = 128 MB.
	if got := after.TotalAlloc - before.TotalAlloc; got > 4<<20 {
		t.Errorf("copying %d prefix windows allocated %d MB, want linear (< 4 MB)", n, got>>20)
	}
	if err := rejectCyclicSettings(copied); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("copied prefix windows: err = %v, want too large (the copy must keep them one container)", err)
	}

	cw := copied.MCPServers["s"].([]any)
	for i, w := range cw {
		s := w.([]any)
		if len(s) != i+1 || cap(s) != i+1 {
			t.Fatalf("window %d: len %d cap %d, want %d / %d", i, len(s), cap(s), i+1, i+1)
		}
		if s[i] != i {
			t.Fatalf("window %d: last element %v, want %d", i, s[i], i)
		}
	}
	a[0] = "changed"
	if cw[n-1].([]any)[0] != 0 {
		t.Error("the copy shares the caller's backing array")
	}
}

// Elements past the longest window are not read (nor copied), windows with
// different capacities of one array come out right, and an append to one
// copied window never writes into another.
func TestR115integCloneWindowCapacities(t *testing.T) {
	a := []any{map[string]any{"k": 0}, 1, 2, 3, "secret past every window"}
	s := Settings{MCPServers: map[string]any{
		"short": a[:2:2],
		"long":  a[:4],
	}}
	if err := cloneCallerSettings(&s); err != nil {
		t.Fatal(err)
	}
	short := s.MCPServers["short"].([]any)
	long := s.MCPServers["long"].([]any)
	if len(short) != 2 || len(long) != 4 || long[3] != 3 || short[1] != 1 {
		t.Fatalf("short %v long %v", short, long)
	}
	if full := long[:cap(long)]; len(full) != 4 {
		t.Errorf("copied window exposes %d elements, want 4", len(full))
	}
	short = append(short, "x")
	if long[2] != 2 {
		t.Errorf("append to one copied window wrote into another: %v", long)
	}
	_ = short
	if short[0].(map[string]any)["k"] != 0 {
		t.Error("element lost")
	}

	// A window inside an element of its own array (a cycle) terminates.
	c := make([]any, 3)
	c[1] = c[:3]
	cs := Settings{MCPServers: map[string]any{"c": c[:2]}}
	if err := cloneCallerSettings(&cs); err != nil {
		t.Fatal(err)
	}
	inner := cs.MCPServers["c"].([]any)[1].([]any)
	if len(inner) != 3 || inner[1].([]any)[1] == nil {
		t.Errorf("cyclic window copy: %v", inner)
	}
}
