package adversarial

import (
	"math/rand"
	"reflect"
	"testing"
)

// r110integCycleThroughMarshaler reports whether v holds a back edge from
// inside a HiddenCycle / PtrHiddenCycle to a container outside it: such a
// cycle makes encoding/json recurse through MarshalJSON until the stack
// overflows, which no guard of the code under test can see (the marshaler is
// a leaf for it).
func r110integCycleThroughMarshaler(v any) bool {
	anc := map[uintptr]int{} // container -> marshaler nesting where it is an ancestor
	found := false
	var walk func(x reflect.Value, m int)
	walk = func(x reflect.Value, m int) {
		if found {
			return
		}
		switch x.Kind() {
		case reflect.Interface:
			if !x.IsNil() {
				walk(x.Elem(), m)
			}
			return
		case reflect.Map, reflect.Slice, reflect.Pointer:
			if x.IsNil() || (x.Kind() == reflect.Slice && x.Len() == 0) {
				return
			}
			p := x.Pointer()
			if am, ok := anc[p]; ok {
				if am < m {
					found = true
				}
				return
			}
			anc[p] = m
			defer delete(anc, p)
		}
		switch x.Kind() {
		case reflect.Map:
			for _, k := range x.MapKeys() {
				walk(x.MapIndex(k), m)
			}
		case reflect.Slice:
			for i := 0; i < x.Len(); i++ {
				walk(x.Index(i), m)
			}
		case reflect.Pointer:
			walk(x.Elem(), m)
		case reflect.Struct:
			inner := m
			if t := x.Type(); t == reflect.TypeOf(HiddenCycle{}) || t == reflect.TypeOf(PtrHiddenCycle{}) {
				inner++
			}
			for i := 0; i < x.NumField(); i++ {
				walk(x.Field(i), inner)
			}
		}
	}
	walk(reflect.ValueOf(v), 0)
	return found
}

// The generator promises that a marshaler's held value points only at its
// own ancestors (marshalerValue). CI ci/r110 found an input whose shared value
// carried a back edge to an outer ancestor into the marshaler, so the Fuzz
// job of FuzzStableJSONString overflowed inside encoding/json.
func TestR110integNoCycleThroughMarshaler(t *testing.T) {
	if r110integCycleThroughMarshaler(Decode([]byte("1(100(78X8XC0022ebB"))) {
		t.Fatal("CI input: a cycle passes through a marshaler")
	}
	r := rand.New(rand.NewSource(110))
	for i := 0; i < 20000; i++ {
		b := make([]byte, 1+r.Intn(64))
		r.Read(b)
		b[0] |= 1 // random-tree mode
		if r110integCycleThroughMarshaler(Decode(b)) {
			t.Fatalf("input %q: a cycle passes through a marshaler", b)
		}
	}
	g := NewGen(110)
	for i := 0; i < 5000; i++ {
		if c := g.Next(); r110integCycleThroughMarshaler(c.Value) {
			t.Fatalf("%s: a cycle passes through a marshaler", c.Name)
		}
	}
}
