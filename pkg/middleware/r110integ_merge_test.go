package middleware

import (
	"reflect"
	"testing"
	"time"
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
// 20,000-level kinds timed out at 10 s under -race). The frames are now also
// in a set. Same-run ratio: 8x the depth may cost at most 24x (quadratic
// would be 64x). The merged result is checked too.
func TestR110integMergeCostIsLinear(t *testing.T) {
	cost := func(d int) time.Duration {
		a, b := r110integChain(d), r110integChain(d)
		best := time.Duration(1 << 62)
		for i := 0; i < 3; i++ {
			start := time.Now()
			out := deepMergeProviderOptionsWith(a, b, nil)
			if el := time.Since(start); el < best {
				best = el
			}
			if !reflect.DeepEqual(out, b) {
				t.Fatalf("depth %d: merged chain differs from the override chain", d)
			}
		}
		return best
	}
	small, large := cost(1000), cost(8000)
	t.Logf("cost 1000 %v, 8000 %v", small, large)
	if large > 24*small && large > 5*time.Millisecond {
		t.Fatalf("depth 8000 cost %v, over 24x depth 1000 (%v): not linear", large, small)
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
