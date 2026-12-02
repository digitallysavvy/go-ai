package prompt

import (
	"reflect"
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
// scanning. Proved without a clock: a long path gets a set, a short one does
// not, and with a set the check answers from the set alone (a path slice that
// lacks the frame does not hide it, a frame that is in the path only is not
// found through the set). The merged result of a deep chain is checked too.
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
	if onMergePath(long, on, long[0]) != true || onMergePath(long, map[mergeFrame]int{}, long[0]) {
		t.Fatal("onMergePath scans the path although the frame set exists")
	}
	for _, d := range []int{1000, 8000} {
		a, b := r110integChain(d), r110integChain(d)
		if out := mergeProviderOptionsDeepWith(a, b, nil); !reflect.DeepEqual(out, b) {
			t.Fatalf("depth %d: merged chain differs from the override chain", d)
		}
	}
}

// Differential (AGENTS.md safety-guard rule): ordinary merges are unchanged,
// and an override that contains itself still replaces the base as it is.
func TestR110integMergeOrdinaryAndSelfContaining(t *testing.T) {
	base := map[string]interface{}{"a": map[string]interface{}{"x": 1, "y": map[string]interface{}{"p": 1}}, "b": 2}
	over := map[string]interface{}{"a": map[string]interface{}{"y": map[string]interface{}{"q": 2}}, "c": 3}
	want := map[string]interface{}{"a": map[string]interface{}{"x": 1, "y": map[string]interface{}{"p": 1, "q": 2}}, "b": 2, "c": 3}
	if got := mergeProviderOptionsDeepWith(base, over, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("ordinary merge: got %v, want %v", got, want)
	}
	self := map[string]interface{}{"k": 1}
	self["self"] = self
	out := mergeProviderOptionsDeepWith(map[string]interface{}{"self": map[string]interface{}{"z": 1}}, self, nil)
	inner, ok := out["self"].(map[string]interface{})
	if !ok || inner["z"] != 1 || inner["k"] != 1 {
		t.Fatalf("self-containing override: got %#v", out["self"])
	}
	if reflect.ValueOf(inner["self"]).Pointer() != reflect.ValueOf(self).Pointer() {
		t.Fatal("self-containing override: the cyclic member is not the override itself")
	}
}
