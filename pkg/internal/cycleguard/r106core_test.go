package cycleguard

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

type r106coreNode struct {
	Name     string                 `json:"name"`
	Kids     []*r106coreNode        `json:"kids,omitempty"`
	Meta     map[string]interface{} `json:"meta,omitempty"`
	Any      interface{}            `json:"any"`
	Hidden   *r106coreNode          `json:"-"`
	hidden   *r106coreNode
	Arr      [2]interface{}
	Zero     struct{}
	When     time.Time
	Raw      json.RawMessage
	Bytes    []byte
	Optional *r106coreNode `json:"opt,omitempty"`
}

// r106coreBuild makes a random value: maps, slices and pointers with shared
// sub-values. With cyc the generator may point back at an ancestor.
func r106coreBuild(rng *rand.Rand, depth int, pool []interface{}, anc *[]interface{}, cyc bool) interface{} {
	if depth <= 0 || rng.Intn(5) == 0 {
		switch rng.Intn(4) {
		case 0:
			return nil
		case 1:
			return "s"
		case 2:
			return float64(rng.Intn(9))
		}
		return true
	}
	if len(pool) > 0 && rng.Intn(4) == 0 {
		return pool[rng.Intn(len(pool))] // shared sub-value, acyclic by construction
	}
	if cyc && len(*anc) > 0 && rng.Intn(6) == 0 {
		return (*anc)[rng.Intn(len(*anc))]
	}
	switch rng.Intn(3) {
	case 0:
		m := map[string]interface{}{}
		*anc = append(*anc, m)
		for i := 0; i < rng.Intn(4); i++ {
			m[fmt.Sprint("k", i)] = r106coreBuild(rng, depth-1, pool, anc, cyc)
		}
		*anc = (*anc)[:len(*anc)-1]
		return m
	case 1:
		n := rng.Intn(4)
		s := make([]interface{}, n)
		*anc = append(*anc, s)
		for i := range s {
			s[i] = r106coreBuild(rng, depth-1, pool, anc, cyc)
		}
		*anc = (*anc)[:len(*anc)-1]
		return s
	}
	n := &r106coreNode{Name: "n"}
	*anc = append(*anc, n)
	n.Any = r106coreBuild(rng, depth-1, pool, anc, cyc)
	if rng.Intn(2) == 0 {
		n.Meta = map[string]interface{}{"x": r106coreBuild(rng, depth-1, pool, anc, cyc)}
	}
	*anc = (*anc)[:len(*anc)-1]
	return n
}

func r106coreJSONCycle(v interface{}) bool {
	_, err := json.Marshal(v)
	if err == nil {
		return false
	}
	var ue *json.UnsupportedValueError
	return errors.As(err, &ue) && strings.Contains(err.Error(), "cycle")
}

// A value json can write has no cycle and a value json reports as a cycle
// has one; a shared sub-value is never a cycle.
func TestR106coreHasCycleAgreesWithEncodingJSON(t *testing.T) {
	rng := rand.New(rand.NewSource(106))
	sawCycle, sawShared := 0, 0
	for i := 0; i < 4000; i++ {
		var pool []interface{}
		for j := 0; j < 3; j++ {
			var anc []interface{}
			pool = append(pool, r106coreBuild(rng, 3, nil, &anc, false))
		}
		var anc []interface{}
		cyc := i%2 == 0
		v := r106coreBuild(rng, 5, pool, &anc, cyc)
		want := r106coreJSONCycle(v)
		if got := HasCycle(v); got != want {
			t.Fatalf("iteration %d: HasCycle=%v, encoding/json cycle=%v for %T", i, got, want, v)
		}
		if want {
			sawCycle++
		} else {
			sawShared++
		}
	}
	if sawCycle < 100 || sawShared < 100 {
		t.Fatalf("generator did not exercise both outcomes: cycle %d acyclic %d", sawCycle, sawShared)
	}
}

func TestR106coreSharedAndEmptyAreNotCycles(t *testing.T) {
	shared := map[string]interface{}{"a": []interface{}{1.0}}
	v := map[string]interface{}{"x": shared, "y": shared, "z": []interface{}{shared, shared}}
	if HasCycle(v) {
		t.Fatal("a value shared twice is not a cycle")
	}
	if _, err := New().Enter(v); err != nil {
		t.Fatal(err)
	}
	// Distinct empty containers and zero-size allocations share addresses.
	e1, e2 := []interface{}{}, []interface{}{}
	z1, z2 := new(struct{}), new(struct{})
	vv := map[string]interface{}{"a": e1, "b": e2, "c": z1, "d": z2, "e": map[string]interface{}{}, "f": []interface{}{e1, e2}}
	if HasCycle(vv) {
		t.Fatal("empty containers / zero-size pointers reported as cycle")
	}
	// Sub-slices of one array: a shorter view inside its parent is no cycle.
	arr := make([]interface{}, 3)
	arr[0] = arr[1:2]
	arr[1] = 1.0
	if HasCycle(arr) {
		t.Fatal("sub-slice inside parent reported as cycle")
	}
	// Enter / Leave pairing: after Leave the same container is fine again.
	p := New()
	r, err := p.Enter(shared)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Enter(shared); !errors.Is(err, ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
	p.Leave(r)
	if p.Depth() != 0 {
		t.Fatalf("depth %d after Leave", p.Depth())
	}
	if _, err := p.Enter(shared); err != nil {
		t.Fatal(err)
	}
}

// Sprint is fmt.Sprint for every acyclic value.
func TestR106coreSprintEqualsFmtForAcyclic(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 2000; i++ {
		var anc []interface{}
		v := r106coreBuild(rng, 4, nil, &anc, false)
		if got, want := Sprint(v), fmt.Sprint(v); got != want {
			// fmt prints pointers inside structs as addresses: only compare
			// values without a *r106coreNode.
			if strings.Contains(want, "0x") {
				continue
			}
			t.Fatalf("Sprint %q != fmt %q", got, want)
		}
	}
	for _, v := range []interface{}{nil, 1, "s", errors.New("e"), time.Unix(0, 0).UTC(), []byte("ab"), map[int]string{1: "a"}, struct{ A, b int }{1, 2}, [2]int{1, 2}, (*int)(nil), []interface{}(nil), map[string]interface{}(nil)} {
		if Sprint(v) != fmt.Sprint(v) {
			t.Fatalf("Sprint(%#v) = %q, fmt = %q", v, Sprint(v), fmt.Sprint(v))
		}
	}
}

func TestR106coreHasCycleJSONView(t *testing.T) {
	n := &r106coreNode{Name: "a"}
	n.Hidden = n // json:"-"
	n.hidden = n // unexported
	if HasCycle(n) {
		t.Fatal("a back pointer json never writes is not a cycle")
	}
	n.Bytes = make([]byte, 1<<20)
	n.Raw = json.RawMessage(`{"a":1}`)
	n.When = time.Now()
	n.Any = map[string]interface{}{"k": []byte("x")}
	if HasCycle(n) {
		t.Fatal("acyclic node reported")
	}
	n.Optional = n
	if !HasCycle(n) {
		t.Fatal("cycle through an exported field not found")
	}
	// A map with non-string keys.
	m := map[int]interface{}{1: nil}
	m[2] = m
	if !HasCycle(m) {
		t.Fatal("cycle through int-keyed map not found")
	}
	// Typed nils.
	var np *r106coreNode
	var nm map[string]interface{}
	var ns []interface{}
	if HasCycle(np) || HasCycle(nm) || HasCycle(ns) || HasCycle(nil) {
		t.Fatal("nil reported as cycle")
	}
}

// A deep legitimate chain stays below the cap and linear.
func TestR106coreDeepChain(t *testing.T) {
	var v interface{} = "leaf"
	for i := 0; i < MaxDepth-5; i++ {
		v = []interface{}{v}
	}
	if HasCycle(v) {
		t.Fatal("chain below the cap reported")
	}
	v = []interface{}{v, v, v, v, v, v}
	if HasCycle(v) {
		t.Fatal("chain below the cap reported")
	}
	for i := 0; i < 20; i++ {
		v = []interface{}{v}
	}
	if !HasCycle(v) {
		t.Fatal("chain past the cap not reported")
	}
}

// A container of scalars holds no reference: HasCycle must not walk it element
// by element (10 ns per byte: 64 MB would take over 600 ms; the skip takes
// microseconds, so the 250 ms bound has a wide margin even on a loaded host).
func TestR106coreHasCycleSkipsScalarContainers(t *testing.T) {
	v := map[string]interface{}{
		"bytes":  make([]byte, 64<<20),
		"floats": make([]float64, 1<<20),
		"strs":   map[string]string{"a": "b"},
		"arr":    [4]int{1, 2, 3, 4},
	}
	start := time.Now()
	if HasCycle(v) {
		t.Fatal("scalar containers reported as a cycle")
	}
	if d := time.Since(start); d > 250*time.Millisecond {
		t.Fatalf("HasCycle took %v on scalar containers", d)
	}
	// A slice of scalars next to a real cycle does not hide it.
	m := map[string]interface{}{"bytes": []byte("x")}
	m["self"] = m
	if !HasCycle(m) {
		t.Fatal("cycle beside a scalar slice not found")
	}
}

// A walk over an ordinary value costs two allocations for the path (the Path and
// a stack of eight, no map): the guard sits on per-chunk and per-call paths.
func TestR106corePathAllocatesOnceForAShallowWalk(t *testing.T) {
	a, b, c := []interface{}{1.0}, map[string]interface{}{"x": 1.0}, new(int)
	vals := []interface{}{a, b, c, "s", 1.0, nil}
	allocs := testing.AllocsPerRun(100, func() {
		p := New()
		for _, v := range vals {
			ref, err := p.Enter(v)
			if err != nil {
				t.Fatal(err)
			}
			p.Leave(ref)
		}
		r1, _ := p.Enter(a)
		r2, _ := p.Enter(b)
		r3, _ := p.Enter(c)
		p.Leave(r3)
		p.Leave(r2)
		p.Leave(r1)
	})
	if allocs > 2 { // the Path and its stack
		t.Fatalf("%v allocations for a shallow walk, want at most 2", allocs)
	}
}

// Past the stack's linear-scan size the map takes over and still detects a
// cycle at any depth, and Leave empties both.
func TestR106corePathDeepUsesSetAndLeavesCleanly(t *testing.T) {
	p := New()
	var refs []Ref
	var held []interface{}
	for i := 0; i < smallPath*3; i++ {
		v := []interface{}{float64(i)}
		held = append(held, v)
		r, err := p.Enter(v)
		if err != nil {
			t.Fatalf("depth %d: %v", i, err)
		}
		refs = append(refs, r)
	}
	for _, v := range held {
		if _, err := p.Enter(v); !errors.Is(err, ErrCycle) {
			t.Fatalf("held container not seen as on the path: %v", err)
		}
	}
	for i := len(refs) - 1; i >= 0; i-- {
		p.Leave(refs[i])
	}
	if p.Depth() != 0 || len(p.set) != 0 {
		t.Fatalf("path not empty: depth %d set %d", p.Depth(), len(p.set))
	}
	// Out-of-order Leave still removes the right entry.
	r1, _ := p.Enter(held[0])
	r2, _ := p.Enter(held[1])
	p.Leave(r1)
	if _, err := p.Enter(held[0]); err != nil {
		t.Fatalf("left container still on the path: %v", err)
	}
	if _, err := p.Enter(held[1]); !errors.Is(err, ErrCycle) {
		t.Fatal("remaining container lost")
	}
	_ = r2
}

// A container shared many times with containers inside it is walked once
// (the memo), whatever the count: 2^40 paths through a ladder of shared pairs.
func TestR106coreHasCycleSharedLadderIsLinear(t *testing.T) {
	var v interface{} = []interface{}{1.0, 2.0}
	for i := 0; i < 40; i++ {
		v = []interface{}{v, v}
	}
	start := time.Now()
	if HasCycle(v) {
		t.Fatal("shared ladder reported as cycle")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("shared ladder took %v", d)
	}
	// Short leaf containers are not memoized but a ladder of them is.
	var w interface{} = map[string]interface{}{"a": 1.0}
	for i := 0; i < 40; i++ {
		w = map[string]interface{}{"x": w, "y": w}
	}
	if HasCycle(w) {
		t.Fatal("shared map ladder reported as cycle")
	}
}

// The reason is reported: a cycle is ErrCycle, a chain past the cap is
// ErrTooDeep (not a cycle), an ordinary value is nil.
func TestR106coreCheckNamesTheReason(t *testing.T) {
	m := map[string]interface{}{"a": 1.0}
	m["self"] = m
	if err := Check(m); !errors.Is(err, ErrCycle) {
		t.Fatalf("cycle: %v", err)
	}
	var v interface{} = "x"
	for i := 0; i < MaxDepth+5; i++ {
		v = []interface{}{v}
	}
	if err := Check(v); !errors.Is(err, ErrTooDeep) || errors.Is(err, ErrCycle) {
		t.Fatalf("deep chain: %v", err)
	}
	if err := Check(map[string]interface{}{"a": []interface{}{1.0}}); err != nil {
		t.Fatalf("ordinary: %v", err)
	}
	if !HasCycle(v) || !HasCycle(m) {
		t.Fatal("HasCycle must stay true for both")
	}
}
