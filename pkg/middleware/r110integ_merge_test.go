package middleware

import (
	"reflect"
	"runtime"
	"testing"
)

func r110integChain(depth int) map[string]interface{} {
	m := map[string]interface{}{"leaf": 1}
	for i := 0; i < depth; i++ {
		m = map[string]interface{}{"x": m, "n": i}
	}
	return m
}

// The cycle check of the merge scanned the whole path at every level, so a
// chain of depth d cost d*d/2 frame comparisons (CI ci/r110: the 10,000- and
// 20,000-level kinds timed out at 10 s under -race). From mergeSetFrom frames
// on the frames are also in a set, and the check asks the set instead of
// scanning. Proved without a clock (round 117: the wall-clock ratio failed
// under host load): a long path gets a set, a short one does not; with a set
// the check answers from the set alone (a path slice that lacks the frame does
// not hide it, a frame that is in the path only is not found through the set);
// and the set is built once per merge, not per level: allocations and
// allocated bytes at depth 8000 are at most 16x those at depth 1000 (measured
// about x8; a set rebuilt at every level allocates per level and comes out
// near x64). The merged result of a deep chain is checked too.
func TestR110integMergeCostIsLinear(t *testing.T) {
	long := make([]mergeFrame, mergeSetFrom)
	for i := range long {
		long[i] = mergeFrame{ptr: uintptr(i + 1), n: 1}
	}
	if mergeSetFor(long[:mergeSetFrom-1]) != nil {
		t.Fatal("a path shorter than mergeSetFrom got a frame set")
	}
	on := mergeSetFor(long)
	if on == nil {
		t.Fatal("a path of mergeSetFrom frames got no frame set: the check scans the path at every level")
	}
	inSetOnly := mergeFrame{ptr: 1000, n: 1}
	on[inSetOnly]++
	if !onMergePath(nil, on, inSetOnly) {
		t.Fatal("onMergePath did not answer from the frame set")
	}
	if !onMergePath(long, on, long[0]) || onMergePath(long, map[mergeFrame]int{}, long[0]) {
		t.Fatal("onMergePath scans the path although the frame set exists")
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	cost := func(d int) (allocs, bytes float64) {
		a, b := r110integChain(d), r110integChain(d)
		if out := deepMergeProviderOptionsWith(a, b, nil); !reflect.DeepEqual(out, b) {
			t.Fatalf("depth %d: merged chain differs from the override chain", d)
		}
		allocs = testing.AllocsPerRun(3, func() { deepMergeProviderOptionsWith(a, b, nil) })
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		for i := 0; i < 3; i++ {
			deepMergeProviderOptionsWith(a, b, nil)
		}
		runtime.ReadMemStats(&m1)
		return allocs, float64(m1.TotalAlloc-m0.TotalAlloc) / 3
	}
	sa, sb := cost(1000)
	ba, bb := cost(8000)
	t.Logf("depth 1000: %.0f allocations / %.0f bytes; depth 8000: %.0f / %.0f", sa, sb, ba, bb)
	if sa < 1 || sb < 1 {
		t.Fatalf("depth 1000 allocated nothing (allocs %.0f, bytes %.0f): the measure is broken", sa, sb)
	}
	if ba > 16*sa || bb > 16*sb {
		t.Fatalf("depth 1000 costs %.0f allocations / %.0f bytes, depth 8000 %.0f / %.0f (x%.1f / x%.1f, bound x16): not linear",
			sa, sb, ba, bb, ba/sa, bb/sb)
	}
}

// Differential (AGENTS.md safety-guard rule): ordinary merges are unchanged,
// and an override that contains itself still replaces the base as it is.
func TestR110integMergeOrdinaryAndSelfContaining(t *testing.T) {
	base := map[string]interface{}{"a": map[string]interface{}{"x": 1, "y": map[string]interface{}{"p": 1}}, "b": 2}
	over := map[string]interface{}{"a": map[string]interface{}{"y": map[string]interface{}{"q": 2}}, "c": 3}
	want := map[string]interface{}{"a": map[string]interface{}{"x": 1, "y": map[string]interface{}{"p": 1, "q": 2}}, "b": 2, "c": 3}
	if got := deepMergeProviderOptionsWith(base, over, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("ordinary merge: got %v, want %v", got, want)
	}
	self := map[string]interface{}{"k": 1}
	self["self"] = self
	out := deepMergeProviderOptionsWith(map[string]interface{}{"self": map[string]interface{}{"z": 1}}, self, nil)
	inner, ok := out["self"].(map[string]interface{})
	if !ok || inner["z"] != 1 || inner["k"] != 1 {
		t.Fatalf("self-containing override: got %#v", out["self"])
	}
	if reflect.ValueOf(inner["self"]).Pointer() != reflect.ValueOf(self).Pointer() {
		t.Fatal("self-containing override: the cyclic member is not the override itself")
	}
}
