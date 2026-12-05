package cycleguard

import (
	"encoding/json"
	"testing"
)

type r105integInner struct {
	Next *r105integOuter
}

// r105integOuter embeds an unexported struct type: encoding/json promotes
// its exported fields, so a cycle through them is a cycle for json too.
type r105integOuter struct {
	r105integInner
	Name string
}

type r105integInnerPtr struct {
	M map[string]interface{}
}

type r105integOuterPtr struct {
	*r105integInnerPtr
}

// r105integPtrMarshaler marshals itself through a pointer receiver: json
// calls it on an addressable value and never walks its fields.
type r105integPtrMarshaler struct {
	Self *r105integHolder
}

func (m *r105integPtrMarshaler) MarshalJSON() ([]byte, error) { return []byte(`"m"`), nil }

type r105integHolder struct {
	V r105integPtrMarshaler
}

func TestR105integHasCycleThroughUnexportedEmbeddedStruct(t *testing.T) {
	o := &r105integOuter{Name: "x"}
	o.Next = o
	if _, err := json.Marshal(o); err == nil {
		t.Fatal("precondition: json.Marshal should see the cycle")
	}
	if !HasCycle(o) {
		t.Fatal("cycle through a promoted field of an unexported embedded struct not found")
	}
	m := map[string]interface{}{}
	m["self"] = m
	p := r105integOuterPtr{&r105integInnerPtr{M: m}}
	if !HasCycle(p) {
		t.Fatal("cycle through an unexported embedded struct pointer not found")
	}
	if HasCycle(&r105integOuter{Name: "acyclic"}) {
		t.Fatal("acyclic embedded struct reported")
	}
}

func TestR105integHasCycleSkipsAddressablePointerMarshaler(t *testing.T) {
	h := &r105integHolder{}
	h.V.Self = h
	if _, err := json.Marshal(h); err != nil {
		t.Fatalf("precondition: json.Marshal calls the marshaler: %v", err)
	}
	if HasCycle(h) {
		t.Fatal("a value json hands to a pointer-receiver marshaler was walked into")
	}
}
