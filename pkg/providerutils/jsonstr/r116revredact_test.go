package jsonstr

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

// Random deep sample of the round-115 generator: constructors are applied to
// random leaves four to five levels deep (the exhaustive run stops at two and
// samples the third), each result checked in every context.
func TestR116revredactRandomDeepDifferential(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	leaves := r115Leaves()
	cases, fails := 0, 0
	iters := 30000
	if r115RaceOn {
		iters = 3000
	}
	for i := 0; i < iters; i++ {
		n := leaves[rng.Intn(len(leaves))]
		depth := 3 + rng.Intn(3)
		for d := 0; d < depth; d++ {
			cs := r115Constructors(n, r115ShortTags(), false)
			n = cs[rng.Intn(len(cs))]
		}
		for sel := 0; sel < 2; sel++ {
			v, tv := n.build(sel)
			for _, c := range r115Contexts(v, tv) {
				cases++
				r115Check(t, &fails, fmt.Sprintf("%s sel=%d %s", n.desc, sel, c.name), c.val, c.twinV, n.typ != n.twin)
			}
		}
	}
	t.Logf("%d cases", cases)
	_ = reflect.TypeOf
}

type r116Cyc struct {
	Next *r116Cyc
	F    func()
	M    map[string]interface{}
	S    []interface{}
}

type r116inner struct {
	F  func()
	P  r115PtrM
	PT r115PtrT
	V  int `json:"v,string"`
}

type r116Outer struct {
	*r116inner
	Z map[string]r115PtrM
	A [2]r115PtrT
}

type r116ZeroV struct{ N int }

func (r116ZeroV) IsZero() bool { return true }

type r116ZeroP struct{ N int }

func (*r116ZeroP) IsZero() bool { return true }

func TestR116revredactCyclesAndDeep(t *testing.T) {
	a := &r116Cyc{F: func() {}}
	a.Next = a
	m := map[string]interface{}{"f": func() {}}
	m["self"] = m
	s := []interface{}{func() {}}
	s[0] = s
	for name, v := range map[string]interface{}{"ptr": a, "map": m, "slice": s, "struct in iface": interface{}(*a)} {
		if _, err := StdMarshalOmittingUnsupported(v); err == nil {
			t.Errorf("%s: cycle produced no error", name)
		}
	}
	// deep nesting: error or success, never a crash or hang
	var deep interface{} = func() {}
	for i := 0; i < 200000; i++ {
		deep = []interface{}{deep}
	}
	if _, err := StdMarshalOmittingUnsupported(deep); err == nil {
		t.Errorf("200k-deep value encoded")
	}
	var deepm interface{} = 1
	for i := 0; i < 200000; i++ {
		deepm = map[string]interface{}{"a": deepm, "f": func() {}}
	}
	if _, err := StdMarshalOmittingUnsupported(deepm); err == nil {
		t.Errorf("200k-deep map encoded")
	}
}

func TestR116revredactEmbeddedPointerUnexportedFunc(t *testing.T) {
	v := r116Outer{r116inner: &r116inner{F: func() {}, V: 3}, Z: map[string]r115PtrM{"a": {}}, A: [2]r115PtrT{}}
	type twinInner struct {
		P  r115PtrM
		PT r115PtrT
		V  int `json:"v,string"`
	}
	type twinOuter struct {
		*twinInner
		Z map[string]r115PtrM
		A [2]r115PtrT
	}
	tw := twinOuter{&twinInner{V: 3}, v.Z, v.A}
	for _, c := range []struct {
		name string
		a, b interface{}
	}{{"val", v, tw}, {"ptr", &v, &tw}, {"inany", []interface{}{v}, []interface{}{tw}}, {"map", map[string]interface{}{"k": v}, map[string]interface{}{"k": tw}}} {
		fails := 0
		r115Check(t, &fails, c.name, c.a, c.b, true)
	}
	// IsZero with omitzero over func-bearing structs
	type withZero struct {
		A r116ZeroV `json:"a,omitzero"`
		B r116ZeroP `json:"b,omitzero"`
		C func()
		D *r116ZeroP `json:"d,omitzero"`
	}
	type twinZero struct {
		A r116ZeroV  `json:"a,omitzero"`
		B r116ZeroP  `json:"b,omitzero"`
		D *r116ZeroP `json:"d,omitzero"`
	}
	w, tz := withZero{C: func() {}, D: &r116ZeroP{}}, twinZero{D: &r116ZeroP{}}
	for _, c := range []struct {
		name string
		a, b interface{}
	}{{"val", w, tz}, {"ptr", &w, &tz}, {"inany", []interface{}{w}, []interface{}{tz}}, {"map", map[string]interface{}{"k": w}, map[string]interface{}{"k": tz}}, {"arr", [1]withZero{w}, [1]twinZero{tz}}} {
		fails := 0
		r115Check(t, &fails, c.name, c.a, c.b, true)
	}
}
