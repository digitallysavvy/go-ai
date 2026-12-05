package cycleguard

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

type r107cgEmb struct {
	E interface{}
}

type r107cgNamed string

func (r107cgNamed) MarshalJSON() ([]byte, error) { return []byte(`"n"`), nil }

type r107cgS struct {
	A      interface{}
	B      []*r107cgS
	C      map[string]string
	D      map[string]*r107cgS
	F      []int
	N      []r107cgNamed
	G      [2]*r107cgS
	Skip   interface{} `json:"-"`
	hidden interface{}
	r107cgEmb
}

type r107cgGen struct {
	rng  *rand.Rand
	pool []interface{} // acyclic shared values
	anc  []interface{} // containers being built (back-edge targets)
	cyc  bool
}

func (g *r107cgGen) scalar() interface{} {
	switch g.rng.Intn(5) {
	case 0:
		return nil
	case 1:
		return "s"
	case 2:
		return float64(g.rng.Intn(9))
	case 3:
		return []byte("xy")
	}
	return map[string]string{"k": "v"}
}

// any returns a value for an interface slot.
func (g *r107cgGen) any(depth int) interface{} {
	if depth <= 0 || g.rng.Intn(5) == 0 {
		return g.scalar()
	}
	if len(g.pool) > 0 && g.rng.Intn(4) == 0 {
		return g.pool[g.rng.Intn(len(g.pool))]
	}
	if g.cyc && len(g.anc) > 0 && g.rng.Intn(6) == 0 {
		return g.anc[g.rng.Intn(len(g.anc))]
	}
	switch g.rng.Intn(5) {
	case 0:
		m := map[string]interface{}{}
		g.anc = append(g.anc, m)
		for i := 0; i < g.rng.Intn(4); i++ {
			m[fmt.Sprint("k", i)] = g.any(depth - 1)
		}
		g.anc = g.anc[:len(g.anc)-1]
		return m
	case 1:
		n := g.rng.Intn(5)
		arr := make([]interface{}, n+2)
		s := arr[:n]
		g.anc = append(g.anc, s)
		for i := range s {
			switch {
			case g.cyc && g.rng.Intn(8) == 0:
				s[i] = arr[:g.rng.Intn(n+3)] // sub-slice of the same array
			default:
				s[i] = g.any(depth - 1)
			}
		}
		g.anc = g.anc[:len(g.anc)-1]
		if g.rng.Intn(3) == 0 {
			return s[:g.rng.Intn(n+1)]
		}
		return s
	case 2:
		return g.node(depth - 1)
	case 3:
		m := map[string]*r107cgS{}
		for i := 0; i < g.rng.Intn(3); i++ {
			m[fmt.Sprint("d", i)] = g.node(depth - 1)
		}
		return m
	}
	return [2]interface{}{g.any(depth - 1), g.any(depth - 1)}
}

func (g *r107cgGen) node(depth int) *r107cgS {
	n := &r107cgS{C: map[string]string{"a": "b"}, F: []int{1, 2}, N: []r107cgNamed{"x"}}
	if depth <= 0 {
		return n
	}
	g.anc = append(g.anc, n)
	defer func() { g.anc = g.anc[:len(g.anc)-1] }()
	if g.rng.Intn(2) == 0 {
		n.A = g.any(depth - 1)
	}
	if g.rng.Intn(2) == 0 {
		n.E = g.any(depth - 1)
	}
	n.Skip = g.any(depth - 1) // never walked by json, may hold anything
	if g.rng.Intn(3) == 0 {
		n.hidden = n
	}
	for i := 0; i < g.rng.Intn(3); i++ {
		n.B = append(n.B, g.node(depth-1))
	}
	if g.cyc && g.rng.Intn(6) == 0 {
		n.B = append(n.B, n)
	}
	if g.rng.Intn(3) == 0 {
		n.D = map[string]*r107cgS{"x": g.node(depth - 1)}
	}
	if g.rng.Intn(4) == 0 {
		n.G[g.rng.Intn(2)] = g.node(depth - 1)
	}
	return n
}

func r107cgJSONCycle(v interface{}) (cyclic bool, other error) {
	_, err := json.Marshal(v)
	if err == nil {
		return false, nil
	}
	var ue *json.UnsupportedValueError
	if errors.As(err, &ue) && strings.Contains(err.Error(), "cycle") {
		return true, nil
	}
	return false, err
}

// Check agrees with encoding/json on 24,000 random values: every value json
// reports as a cycle is ErrCycle, every value json writes is nil.
func TestR107cgCheckAgreesWithEncodingJSON(t *testing.T) {
	rng := rand.New(rand.NewSource(107))
	sawCycle, sawOK := 0, 0
	n := r111gIterations(24000, 4000)
	for i := 0; i < n; i++ {
		g := &r107cgGen{rng: rng}
		for j := 0; j < 3; j++ {
			g.pool = append(g.pool, g.any(3))
		}
		g.cyc = i%2 == 0
		g.anc = nil
		v := g.any(5)
		if i%3 == 0 {
			v = g.node(4)
		}
		want, other := r107cgJSONCycle(v)
		if other != nil {
			t.Fatalf("iteration %d: unexpected json error %v", i, other)
		}
		err := Check(v)
		if want && !errors.Is(err, ErrCycle) {
			t.Fatalf("iteration %d: json reports a cycle, Check = %v (%T)", i, err, v)
		}
		if !want && err != nil {
			t.Fatalf("iteration %d: json writes the value, Check = %v (%T)", i, err, v)
		}
		if HasCycle(v) != want {
			t.Fatalf("iteration %d: HasCycle disagrees", i)
		}
		if want {
			sawCycle++
		} else {
			sawOK++
		}
	}
	if sawCycle < n/24 || sawOK < n/24 { // 1000 of 24000
		t.Fatalf("generator did not exercise both outcomes: cycle %d ok %d", sawCycle, sawOK)
	}
}

// Enter at depth 24, deeper at 25 (the map takes over), Leave in both orders:
// the pairing holds across the switch and a Path reused after it shrank.
func TestR107cgPathSwitchPairing(t *testing.T) {
	mk := func(n int) []interface{} {
		out := make([]interface{}, n)
		for i := range out {
			out[i] = []interface{}{float64(i)}
		}
		return out
	}
	held := mk(smallPath + 3)
	p := New()
	refs := make([]Ref, 0, len(held))
	for _, v := range held[:smallPath] { // stack exactly smallPath: no set yet
		r, err := p.Enter(v)
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, r)
	}
	if p.set != nil {
		t.Fatal("set built too early")
	}
	for _, v := range held[smallPath:] {
		r, err := p.Enter(v)
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, r)
	}
	// Left in the middle (out of order) after the switch.
	p.Leave(refs[smallPath-1])
	if _, err := p.Enter(held[smallPath-1]); err != nil {
		t.Fatalf("left value still on the path: %v", err)
	}
	for _, v := range held[:smallPath-1] {
		if _, err := p.Enter(v); !errors.Is(err, ErrCycle) {
			t.Fatal("entered-before-the-switch value lost")
		}
	}
	// Shrink to empty and reuse.
	for len(p.stack) > 0 {
		p.Leave(p.stack[len(p.stack)-1])
	}
	if len(p.set) != 0 {
		t.Fatalf("set not empty: %d", len(p.set))
	}
	r, err := p.Enter(held[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Enter(held[0]); !errors.Is(err, ErrCycle) {
		t.Fatal("reused path lost its entry")
	}
	p.Leave(r)
}

// Cycle shapes the scalar skip and the memo must not hide.
func TestR107cgSkipAndMemoKeepCycles(t *testing.T) {
	// typed containers with pointer / interface elements are walked.
	type T struct{ Self *T }
	t1 := &T{}
	t1.Self = t1
	cases := map[string]interface{}{
		"[]*T":            []*T{t1},
		"map[string]*T":   map[string]*T{"a": t1},
		"[1]*T":           [1]*T{t1},
		"[]struct{*T}":    []struct{ P *T }{{t1}},
		"iface under any": []interface{}{[]interface{}{t1}},
		"map[string][]any": func() interface{} {
			m := map[string][]interface{}{}
			s := []interface{}{nil}
			s[0] = s
			m["a"] = s
			return m
		}(),
		"map[string]any ky": func() interface{} { m := map[string]interface{}{}; m["a"] = map[string]interface{}{"b": m}; return m }(),
	}
	for name, v := range cases {
		if !errors.Is(Check(v), ErrCycle) {
			t.Errorf("%s: cycle missed", name)
		}
	}
	// Shared and memoized (long leaf, then reached again from a place
	// whose ancestor it does not reach): no cycle.
	long := make([]interface{}, 20)
	for i := range long {
		long[i] = float64(i)
	}
	nest := []interface{}{long}
	v := map[string]interface{}{"a": nest, "b": []interface{}{nest, long}, "c": long[:5]}
	if err := Check(v); err != nil {
		t.Fatalf("shared acyclic: %v", err)
	}
	// A memoized container that reaches an ancestor was already reported.
	anc := map[string]interface{}{}
	mid := []interface{}{anc}
	for i := 0; i < 9; i++ {
		mid = append(mid, float64(i))
	}
	anc["m"] = mid
	if !errors.Is(Check(map[string]interface{}{"x": anc, "y": mid}), ErrCycle) {
		t.Fatal("cycle through memoized container missed")
	}
	if !errors.Is(Check(map[string]interface{}{"y": mid, "x": anc}), ErrCycle) {
		t.Fatal("cycle through memoized container missed (order)")
	}
}

// A short leaf reached very many times stays cheap (bounded), and a deep
// shared bottom reached shallow is fine.
func TestR107cgShortLeafManyVisits(t *testing.T) {
	leaf := map[string]interface{}{"a": 1.0}
	top := make([]interface{}, 200000)
	for i := range top {
		top[i] = leaf
	}
	if err := Check(top); err != nil {
		t.Fatal(err)
	}
}
