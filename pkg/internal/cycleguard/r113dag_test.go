package cycleguard

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

func r113dagChain(depth int, leaf interface{}) interface{} {
	v := leaf
	for i := 0; i < depth; i++ {
		v = map[string]interface{}{"c": v}
	}
	return v
}

// Visit / Finish: a container done clean is skipped, but not where a fresh
// walk from the new position would reach MaxDepth (the walk then gives its
// own ErrTooDeep).
func TestR113dagDoneVisitKeepsTheNestingLimit(t *testing.T) {
	var d Done
	p := New()
	shared := r113dagChain(100, map[string]interface{}{"x": 1.0}).(map[string]interface{})
	tok, skip := d.Visit(shared, p)
	if skip {
		t.Fatal("skipped before it was walked")
	}
	walk := func(v interface{}) { // a plain walk with the path, as a caller does
		var rec func(v interface{})
		rec = func(v interface{}) {
			m, ok := v.(map[string]interface{})
			if !ok {
				return
			}
			ref, err := p.Enter(m)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range m {
				rec(e)
			}
			p.Leave(ref)
		}
		rec(v)
	}
	walk(shared)
	d.Finish(tok, p)
	if d.Len() != 1 {
		t.Fatalf("recorded %d, want 1", d.Len())
	}
	// Shallow: skipped.
	if _, skip := d.Visit(shared, p); !skip {
		t.Fatal("a done container at depth 0 was not skipped")
	}
	// Deep: MaxDepth-50 containers on the path, 101 levels below: a fresh walk
	// would pass MaxDepth, so no skip.
	keep := make([]map[string]interface{}, 0, MaxDepth) // alive: an address is an identity
	deep := New()
	for i := 0; i < MaxDepth-50; i++ {
		keep = append(keep, map[string]interface{}{"i": float64(i)})
		if _, err := deep.Enter(keep[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, skip := d.Visit(shared, deep); skip {
		t.Fatal("skipped where a walk would pass the nesting limit")
	}
	// Just inside the limit: skipped, and the path's peak counts the skipped levels.
	inside := New()
	for i := 0; i < MaxDepth-101; i++ {
		if _, err := inside.Enter(keep[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, skip := d.Visit(shared, inside); !skip {
		t.Fatal("not skipped where the walk fits")
	}
	if inside.peak != MaxDepth {
		t.Fatalf("peak %d after the skip, want %d (the skipped levels count for the parent)", inside.peak, MaxDepth)
	}
}

// Covered / Add: a visit at a smaller depth than the recorded one is walked
// again and replaces the entry.
func TestR113dagDoneCoveredDepth(t *testing.T) {
	var d Done
	m := map[string]interface{}{"a": 1.0}
	d.Add(m, 5)
	if d.Covered(m, 4) {
		t.Fatal("covered at a smaller depth")
	}
	if !d.Covered(m, 5) || !d.Covered(m, 9) {
		t.Fatal("not covered at an equal or greater depth")
	}
	d.Add(m, 2)
	if !d.Covered(m, 3) {
		t.Fatal("entry not replaced by the shallower walk")
	}
	if d.Covered(1.5, 0) || d.Covered(map[string]interface{}{}, 0) {
		t.Fatal("a scalar or an empty map is never covered")
	}
}

func TestR113dagExpandedSizeVisitsASharedDAGOncePerNode(t *testing.T) {
	for _, l := range adversarial.Ladders {
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "expandedCounter.count", l.Name, 12, 100, func(levels int) int {
				c := expandedCounter{limit: 1 << 30, on: New()}
				c.count(reflect.ValueOf(l.Build(levels)))
				return c.steps
			})
		})
	}
	// The size is the JSON form's: 2^k leaves plus the containers.
	// LadderMap(k): 2^k leaf maps {"leaf": 1} of 2 values each, 2^k - 1 inner maps.
	if n, want := ExpandedSize(adversarial.LadderMap(10), 1<<30), (1<<10)*2+(1<<10)-1; n != want {
		t.Fatalf("size %d, want %d", n, want)
	}
	if n := ExpandedSize(adversarial.LadderMap(60), 1000); n != 1001 {
		t.Fatalf("saturated size %d, want 1001", n)
	}
	if n := ExpandedSize(map[string]interface{}{"a": []interface{}{1.0, "x"}}, 100); n != 4 {
		t.Fatalf("size %d, want 4", n)
	}
}
