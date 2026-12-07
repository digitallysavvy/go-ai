package cycleguard

import (
	"errors"
	"reflect"
	"testing"
)

// Mutation survivors of the cycleguard shard (round 112, a2misc).

// An empty map or slice has nothing inside to walk: EnterValue hands back the
// zero Ref and puts nothing on the path (cycleguard.go:85, `rv.Len() == 0`).
func TestR112a2miscEnterValueEmptyContainerIsNotRecorded(t *testing.T) {
	for _, v := range []interface{}{map[string]int{}, []int{}, make([]interface{}, 0, 4), map[int]interface{}{}} {
		p := New()
		ref, err := p.EnterValue(reflect.ValueOf(v))
		if err != nil {
			t.Fatalf("%T: %v", v, err)
		}
		if ref != (Ref{}) {
			t.Errorf("%T: empty container returned a non-zero ref %+v", v, ref)
		}
		if len(p.stack) != 0 || p.set != nil {
			t.Errorf("%T: empty container was recorded on the path (stack %d)", v, len(p.stack))
		}
	}
	// A one-element container is recorded (the other side of the guard).
	p := New()
	ref, err := p.EnterValue(reflect.ValueOf([]int{1}))
	if err != nil || ref == (Ref{}) || len(p.stack) != 1 {
		t.Errorf("one-element slice: ref %+v err %v stack %d", ref, err, len(p.stack))
	}
}

type r112a2miscTextOnly struct{ Loop map[string]interface{} }

func (r112a2miscTextOnly) MarshalText() ([]byte, error) { return []byte("t"), nil }

type r112a2miscJSONOnly struct{ Loop map[string]interface{} }

func (r112a2miscJSONOnly) MarshalJSON() ([]byte, error) { return []byte(`"j"`), nil }

// encoding/json hands a value with MarshalJSON or MarshalText (either one
// alone) to that method and never walks its fields: a self-reference inside is
// not a cycle in the json view (cycleguard.go:423, `||` of the two marshalers).
func TestR112a2miscJSONLeafNeedsEitherMarshaler(t *testing.T) {
	cyc := func() map[string]interface{} {
		m := map[string]interface{}{}
		m["self"] = m
		return m
	}
	text := r112a2miscTextOnly{Loop: cyc()}
	js := r112a2miscJSONOnly{Loop: cyc()}
	// by value: not addressable, so only the value type's own method set counts
	for _, v := range []interface{}{text, js} {
		if err := Check(v); err != nil {
			t.Errorf("%T: json view walked into a marshaler: %v", v, err)
		}
		if hasCycle(v, true) {
			t.Errorf("%T: hasCycle(json) true", v)
		}
	}
	// the fmt view does not treat either as a leaf and does find the cycle
	for _, v := range []interface{}{text, js} {
		if !hasCycle(v, false) {
			t.Errorf("%T: fmt view missed the cycle", v)
		}
	}
}

type r112a2miscStringer struct{ Self *r112a2miscStringer }

func (r112a2miscStringer) String() string { return "s" }

// The validator view has no marshaler or Stringer leaves: a struct with a
// String method is walked and its cycle found (cycleguard.go:419, tags guard).
func TestR112a2miscValidateViewWalksStringers(t *testing.T) {
	s := &r112a2miscStringer{}
	s.Self = s
	if err := CheckValidate(s); !errors.Is(err, ErrCycle) {
		t.Errorf("CheckValidate(stringer cycle) = %v, want ErrCycle", err)
	}
	// control: the fmt view takes the Stringer as a leaf and does not walk it
	if hasCycle(s, false) {
		t.Error("fmt view walked into a Stringer")
	}
}

type r112a2miscInner struct {
	Loop *r112a2miscInner `json:"x"`
	B    int
}

type r112a2miscOuter struct {
	r112a2miscInner
	X int `json:"x"`
}

type r112a2miscOuterPtr struct {
	*r112a2miscInner
	X int `json:"x"`
}

// A promoted field shadowed by an outer field of the same json name is never
// written by encoding/json, so a cycle through it is not met (cycleguard.go:499,
// `len(index) > 1`: a promoted field is read by its full index, not by walking
// the whole embedded struct).
func TestR112a2miscShadowedPromotedFieldIsNotWalked(t *testing.T) {
	var o r112a2miscOuter
	o.Loop = &o.r112a2miscInner
	o.Loop.Loop = o.Loop
	if err := Check(o); err != nil {
		t.Errorf("shadowed embedded cycle reported: %v", err)
	}
	op := &r112a2miscOuterPtr{r112a2miscInner: &r112a2miscInner{}}
	op.Loop = op.r112a2miscInner
	if err := Check(op); err != nil {
		t.Errorf("shadowed embedded (pointer) cycle reported: %v", err)
	}
}

type r112a2miscPromoted struct {
	r112a2miscInner
}

// control: the same cycle without the shadowing is found through the promoted
// field.
func TestR112a2miscPromotedFieldCycleIsFound(t *testing.T) {
	var o r112a2miscPromoted
	o.Loop = &o.r112a2miscInner
	if err := Check(o); !errors.Is(err, ErrCycle) {
		t.Errorf("promoted cycle: %v, want ErrCycle", err)
	}
	if err := Check(&o); !errors.Is(err, ErrCycle) {
		t.Errorf("promoted cycle via pointer: %v, want ErrCycle", err)
	}
}
