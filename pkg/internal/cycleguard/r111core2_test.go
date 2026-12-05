package cycleguard

import (
	"strings"
	"testing"
)

func r111core2Chain(n int) interface{} {
	var v interface{} = "leaf"
	for i := 0; i < n; i++ {
		v = []interface{}{v}
	}
	return v
}

// A value nested past MaxDepth is not a cycle: HasCycle is true for it (do
// not walk), Check says which, and Sprint must not call it circular.
func TestR111core2DeepChainIsNotCircular(t *testing.T) {
	for _, tc := range []struct {
		n        int
		deep     bool
		circular bool
	}{{MaxDepth - 1, false, false}, {MaxDepth + 1, true, false}} {
		v := r111core2Chain(tc.n)
		if got := HasCycle(v); got != tc.deep {
			t.Errorf("n=%d HasCycle=%v want %v", tc.n, got, tc.deep)
		}
		if err := Check(v); (err != nil) != tc.deep {
			t.Errorf("n=%d Check=%v", tc.n, err)
		}
		if s := Sprint(v); strings.Contains(s, "circular") {
			t.Errorf("n=%d Sprint calls an acyclic value circular: %.60s", tc.n, s)
		}
	}
	if s := Sprint(r111core2Chain(MaxDepth + 1)); !strings.Contains(s, "deep") {
		t.Errorf("too-deep Sprint text = %.80s", s)
	}
	self := []interface{}{nil}
	self[0] = self
	if s := Sprint(self); !strings.HasPrefix(s, "[circular") {
		t.Errorf("cyclic Sprint = %q", s)
	}
}

type r111core2SelfP *r111core2SelfP

type r111core2Holder struct {
	F r111core2SelfP
}

type r111core2Node struct {
	Name string
	Next *r111core2Node
	Kids []*r111core2Node
}

func TestR111core2CheckValidate(t *testing.T) {
	var p r111core2SelfP
	p = &p
	if err := CheckValidate(&r111core2Holder{F: p}); err != ErrCycle {
		t.Errorf("type P *P holder: %v", err)
	}
	if err := CheckValidate(nil); err != nil {
		t.Error(err)
	}
	// ordinary input: a list, a tree, a shared node, a non-struct
	shared := &r111core2Node{Name: "s"}
	ok := &r111core2Node{Name: "a", Next: shared, Kids: []*r111core2Node{shared, shared}}
	for _, v := range []interface{}{ok, *ok, map[string]interface{}{"a": 1}, []int{1}, "x", 3} {
		if err := CheckValidate(v); err != nil {
			t.Errorf("%T: %v", v, err)
		}
	}
	// a cycle through a pointer field is found; through an undived slice not
	a := &r111core2Node{Name: "a"}
	a.Next = a
	if err := CheckValidate(a); err != ErrCycle {
		t.Errorf("pointer cycle: %v", err)
	}
	b := &r111core2Node{Name: "b"}
	b.Kids = []*r111core2Node{b}
	if err := CheckValidate(b); err != nil {
		t.Errorf("undived slice cycle: %v", err)
	}
}

type r111core2MarshalList []interface{}

func (r111core2MarshalList) MarshalJSON() ([]byte, error) { return []byte("[]"), nil }

func TestR111core2CheckContainers(t *testing.T) {
	a := &r111core2Node{Name: "a"}
	a.Next = a
	if err := CheckContainers(a); err != nil {
		t.Errorf("struct is a leaf: %v", err)
	}
	if err := CheckContainers(map[string]interface{}{"k": a, "n": nil}); err != nil {
		t.Errorf("map of struct: %v", err)
	}
	l := r111core2MarshalList{nil}
	l[0] = l
	if err := CheckContainers(l); err != ErrCycle {
		t.Errorf("marshaler slice: %v", err)
	}
	m := map[string]interface{}{}
	m["m"] = m
	if err := CheckContainers(&m); err != ErrCycle {
		t.Errorf("map: %v", err)
	}
	if err := CheckContainers(r111core2Chain(MaxDepth + 1)); err != ErrTooDeep {
		t.Errorf("deep: %v", err)
	}
	if err := CheckContainers(nil); err != nil {
		t.Error(err)
	}
}
