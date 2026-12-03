package jsonorder

import (
	"encoding/json"
	"math"
	"testing"
)

// nullNonFinite keeps the empty containers a nil plain map / slice copies to.
func TestR116crcoreNullNonFiniteNilContainers(t *testing.T) {
	var nm map[string]interface{}
	var ns []interface{}
	var nf []float64
	var nt map[string]float64
	in := map[string]interface{}{"m": nm, "s": ns, "f": nf, "t": nt, "n": math.NaN()}
	b, err := json.Marshal(nullNonFinite(in))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"f":[],"m":{},"n":null,"s":[],"t":null}`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

// A shared container reused deeper than the depth bound fails as a fresh walk
// does: the memo carries its height.
func TestR116crcoreNullNonFiniteSharedDepth(t *testing.T) {
	var deep interface{} = map[string]interface{}{"x": 1.0}
	for i := 0; i < nonFiniteSentinelDepth-3; i++ {
		deep = []interface{}{deep}
	}
	shared := deep
	// shared first at depth 1 (ok), then again under 10 more levels.
	var holder interface{} = shared
	for i := 0; i < 10; i++ {
		holder = []interface{}{holder}
	}
	// Force the memo on: many distinct visits first.
	pad := make([]interface{}, 70000)
	for i := range pad {
		pad[i] = map[string]interface{}{"k": 1.0}
	}
	in := []interface{}{pad, []interface{}{shared}, holder}
	if _, err := json.Marshal(nullNonFinite(in)); err == nil {
		t.Fatal("a value nested past the bound must still fail to marshal")
	}
}

// reorder on an *Object / slice ladder (every level holds the level below
// twice, 2^40 paths) finishes, and its output keeps the hint's order.
func TestR116crcoreReorderLadder(t *testing.T) {
	leaf := &Object{keys: []string{"b", "a"}, vals: map[string]interface{}{"a": 1.0, "b": 2.0}}
	var tree interface{} = leaf
	var hint interface{} = &Object{keys: []string{"a", "b"}, vals: map[string]interface{}{}}
	for i := 0; i < 40; i++ {
		tree = &Object{keys: []string{"y", "x"}, vals: map[string]interface{}{"x": tree, "y": tree}}
		hint = &Object{keys: []string{"x", "y"}, vals: map[string]interface{}{"x": hint, "y": hint}}
	}
	done := make(chan interface{}, 1)
	go func() { done <- reorder(tree, hint) }()
	got := <-done
	o := got.(*Object)
	if len(o.keys) != 2 || o.keys[0] != "x" || o.keys[1] != "y" {
		t.Fatalf("keys %v", o.keys)
	}
	// plain-value output is the same as before: small tree, hint order then sorted rest
	small := reorder(&Object{keys: []string{"c", "b", "a"}, vals: map[string]interface{}{"a": 1.0, "b": 2.0, "c": 3.0}},
		&Object{keys: []string{"b"}, vals: map[string]interface{}{}})
	if k := small.(*Object).keys; len(k) != 3 || k[0] != "b" || k[1] != "a" || k[2] != "c" {
		t.Fatalf("small keys %v", k)
	}
}
