package middleware

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

// r107rtCycle returns maps m0 -> m1 -> ... -> m(n-1) -> m0 under key "k",
// each with one extra scalar member so the lengths are equal.
func r107rtCycle(n int, tag string) map[string]interface{} {
	ms := make([]map[string]interface{}, n)
	for i := range ms {
		ms[i] = map[string]interface{}{tag: float64(i)}
	}
	for i := range ms {
		ms[i]["k"] = ms[(i+1)%n]
	}
	return ms[0]
}

func r107rtChain(n int) map[string]interface{} {
	root := map[string]interface{}{"leaf": 1.0}
	cur := root
	for i := 0; i < n; i++ {
		next := map[string]interface{}{"leaf": float64(i)}
		cur["k"] = next
		cur = next
	}
	return root
}

func r107rtDone(t *testing.T, name string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s: did not finish", name)
	}
}

type r107rtTypedMap map[string]interface{}

func TestR107rtDeepMergeCycleShapes(t *testing.T) {
	typed := r107rtTypedMap{"a": 1.0}
	typed["k"] = typed
	cases := map[string][2]map[string]interface{}{
		"override self":         {{"k": map[string]interface{}{"x": 1.0}}, r107rtCycle(1, "o")},
		"both self":             {r107rtCycle(1, "b"), r107rtCycle(1, "o")},
		"alternating 2 vs 3":    {r107rtCycle(2, "b"), r107rtCycle(3, "o")},
		"alternating 3 vs 2":    {r107rtCycle(3, "b"), r107rtCycle(2, "o")},
		"base only cyclic":      {r107rtCycle(2, "b"), {"k": map[string]interface{}{"k": map[string]interface{}{"z": 1.0}}}},
		"override cyclic deep":  {r107rtChain(50), r107rtCycle(4, "o")},
		"through typed map":     {{"k": map[string]interface{}{"a": 2.0}}, {"k": typed}},
		"cycle under other key": {{"p": r107rtCycle(2, "b")}, {"p": r107rtCycle(2, "o")}},
	}
	for name, c := range cases {
		c := c
		r107rtDone(t, name, func() {
			got := deepMergeProviderOptions(c[0], c[1])
			if got == nil {
				t.Errorf("%s: nil result", name)
			}
			// The cycle is cut at once: the merged chain is a few levels
			// long, not the depth cap.
			seen := map[uintptr]bool{}
			n := 0
			for cur := got; len(cur) > 0 && !seen[reflect.ValueOf(cur).Pointer()]; n++ {
				seen[reflect.ValueOf(cur).Pointer()] = true
				cur, _ = cur["k"].(map[string]interface{})
			}
			if n >= 100 {
				t.Errorf("%s: merged %d levels deep, the cycle was not cut", name, n)
			}
		})
	}
}

func TestR107rtDeepMergeDepthCapAndShared(t *testing.T) {
	r107rtDone(t, "chain", func() {
		got := deepMergeProviderOptions(r107rtChain(12000), r107rtChain(12000))
		n := 0
		for cur := got; cur != nil; n++ {
			cur, _ = cur["k"].(map[string]interface{})
		}
		// 12000 levels exist; the merge stops at the cap and the rest is the
		// override as it is.
		if n < 12000 {
			t.Errorf("chain truncated to %d levels", n)
		}
	})
	// A shared acyclic value on two keys is merged twice, not a cycle.
	shared := map[string]interface{}{"x": map[string]interface{}{"y": 1.0}}
	got := deepMergeProviderOptions(
		map[string]interface{}{"a": map[string]interface{}{"x": map[string]interface{}{"b": 2.0}}, "c": map[string]interface{}{"x": map[string]interface{}{"b": 2.0}}},
		map[string]interface{}{"a": shared, "c": shared})
	for _, k := range []string{"a", "c"} {
		x := got[k].(map[string]interface{})["x"].(map[string]interface{})
		if x["y"] != 1.0 || x["b"] != 2.0 {
			t.Fatalf("%s merged wrong: %v", k, got[k])
		}
	}
	// A sub-map the same length as its parent is not the parent.
	parent := map[string]interface{}{"n": map[string]interface{}{"m": map[string]interface{}{"v": 1.0}}}
	base := map[string]interface{}{"n": map[string]interface{}{"m": map[string]interface{}{"w": 2.0}}}
	got = deepMergeProviderOptions(base, parent)
	if m := got["n"].(map[string]interface{})["m"].(map[string]interface{}); m["v"] != 1.0 || m["w"] != 2.0 {
		t.Fatalf("nested merge: %v", got)
	}
	// Two distinct empty maps.
	got = deepMergeProviderOptions(map[string]interface{}{"a": map[string]interface{}{}}, map[string]interface{}{"a": map[string]interface{}{}})
	if len(got["a"].(map[string]interface{})) != 0 {
		t.Fatalf("empty: %v", got)
	}
}

func r107rtClone(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		o := make(map[string]interface{}, len(x))
		for k, e := range x {
			o[k] = r107rtClone(e)
		}
		return o
	case []interface{}:
		o := make([]interface{}, len(x))
		for i, e := range x {
			o[i] = r107rtClone(e)
		}
		return o
	}
	return v
}

func TestR107rtDeepMergeDifferentialInputsUnmodified(t *testing.T) {
	for seed := int64(1000); seed < 1600; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		bm, _ := g.value(6).(map[string]interface{})
		om, _ := g.value(6).(map[string]interface{})
		// Overlay the two so nested keys collide.
		bm2 := map[string]interface{}{"a": bm, "b": map[string]interface{}{"c": om}}
		om2 := map[string]interface{}{"a": om, "b": map[string]interface{}{"c": bm}}
		bs, os := r107rtClone(bm2), r107rtClone(om2)
		got := deepMergeProviderOptions(bm2, om2)
		if want := r106rtDeepMergeRef(bm2, om2); !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: differs", seed)
		}
		if !reflect.DeepEqual(bs, r107rtClone(bm2)) || !reflect.DeepEqual(os, r107rtClone(om2)) {
			t.Fatalf("seed %d: input modified", seed)
		}
	}
}

func r107rtRealistic() (base, over map[string]interface{}) {
	mk := func(p string, off int) map[string]interface{} {
		m := map[string]interface{}{}
		for i := 0; i < 6; i++ {
			m[fmt.Sprintf("%s%d", p, i+off)] = float64(i)
		}
		m["nested"] = map[string]interface{}{"a": 1.0, "b": "x", "c": map[string]interface{}{"d": true, "e": 2.0}}
		return m
	}
	base = map[string]interface{}{"openai": mk("o", 0), "anthropic": mk("a", 0), "google": mk("g", 0)}
	over = map[string]interface{}{"openai": mk("o", 3), "anthropic": mk("a", 3), "google": mk("g", 3)}
	return
}

func BenchmarkR107rtDeepMerge(b *testing.B) {
	base, over := r107rtRealistic()
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = deepMergeProviderOptions(base, over)
		}
	})
	b.Run("ref4f4eb4625", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = r106rtDeepMergeRef(base, over)
		}
	})
}
