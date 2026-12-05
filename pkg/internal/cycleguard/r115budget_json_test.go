package cycleguard

import (
	"encoding/json"
	"reflect"
	"testing"
)

// r115budget: the pre-pass (CountJSON) against encoding/json over GENERATED
// field positions: a two-child struct whose fields L and R carry every pair of
// tag variants (none, renamed, same name, omitempty, string, "-", name "-")
// and hold the next level in every container kind (interface, slice, map,
// array, pointer to interface, slice of pointers, embedded exported struct).
// For each position json.Marshal's output grows exponentially with the levels
// if and only if the pre-pass reports it (the hand table of r114revdag covers
// unexported and embedded-unexported positions, marshalers and typed
// containers, which reflect.StructOf cannot make).

var r115budgetTags = []string{"", `json:"l"`, `json:"l,omitempty"`, `json:",string"`, `json:"-"`, `json:"-,"`, `json:"x"`, `json:",omitempty"`}

type r115budgetKind struct {
	name string
	typ  reflect.Type
	wrap func(child reflect.Value) reflect.Value
}

func r115budgetKinds() []r115budgetKind {
	anyT := reflect.TypeOf((*any)(nil)).Elem()
	return []r115budgetKind{
		{"interface", anyT, func(c reflect.Value) reflect.Value { v := reflect.New(anyT).Elem(); v.Set(c); return v }},
		{"slice", reflect.SliceOf(anyT), func(c reflect.Value) reflect.Value {
			s := reflect.MakeSlice(reflect.SliceOf(anyT), 1, 1)
			s.Index(0).Set(c)
			return s
		}},
		{"map", reflect.MapOf(reflect.TypeOf(""), anyT), func(c reflect.Value) reflect.Value {
			m := reflect.MakeMap(reflect.MapOf(reflect.TypeOf(""), anyT))
			m.SetMapIndex(reflect.ValueOf("a"), c)
			return m
		}},
		{"array", reflect.ArrayOf(2, anyT), func(c reflect.Value) reflect.Value {
			a := reflect.New(reflect.ArrayOf(2, anyT)).Elem()
			a.Index(0).Set(c)
			a.Index(1).Set(c)
			return a
		}},
		{"pointer to interface", reflect.PointerTo(anyT), func(c reflect.Value) reflect.Value {
			p := reflect.New(anyT)
			p.Elem().Set(c)
			return p
		}},
		{"slice of pointers", reflect.SliceOf(reflect.PointerTo(anyT)), func(c reflect.Value) reflect.Value {
			p := reflect.New(anyT)
			p.Elem().Set(c)
			s := reflect.MakeSlice(reflect.SliceOf(reflect.PointerTo(anyT)), 1, 1)
			s.Index(0).Set(p)
			return s
		}},
	}
}

func r115budgetLadder(k int, lt, rt string, kind r115budgetKind) (any, bool) {
	st := reflect.StructOf([]reflect.StructField{
		{Name: "L", Type: kind.typ, Tag: reflect.StructTag(lt)},
		{Name: "R", Type: kind.typ, Tag: reflect.StructTag(rt)},
	})
	cur := reflect.New(st) // the base: both children zero
	for i := 0; i < k; i++ {
		next := reflect.New(st)
		child := reflect.ValueOf(cur.Interface())
		next.Elem().Field(0).Set(kind.wrap(child))
		next.Elem().Field(1).Set(kind.wrap(child))
		cur = next
	}
	return cur.Interface(), true
}

func TestR115budgetJSONPositionsGenerated(t *testing.T) {
	checked, grew := 0, 0
	for _, kind := range r115budgetKinds() {
		for _, lt := range r115budgetTags {
			for _, rt := range r115budgetTags {
				small, _ := r115budgetLadder(4, lt, rt, kind)
				big, _ := r115budgetLadder(9, lt, rt, kind)
				s, err1 := json.Marshal(small)
				b, err2 := json.Marshal(big)
				if err1 != nil || err2 != nil {
					t.Fatalf("%s %q %q: marshal: %v %v", kind.name, lt, rt, err1, err2)
				}
				grows := len(b) > 8*len(s)
				exceeded := JSONExceeds(big, 100)
				if grows != exceeded {
					t.Errorf("%s L %q R %q: json grows 2^k = %v (%d -> %d bytes), pre-pass exceeded = %v", kind.name, lt, rt, grows, len(s), len(b), exceeded)
				}
				checked++
				if grows {
					grew++
				}
			}
		}
	}
	if grew == 0 || grew == checked {
		t.Fatalf("degenerate generation: %d of %d positions grow", grew, checked)
	}
	t.Logf("%d positions, %d grow exponentially", checked, grew)
}

// Name conflicts: two embedded structs with the same exported field name at
// the same depth drop each other, so nothing is written and nothing repeats.
type r115budgetConflictA struct{ L *r115budgetConflict }
type r115budgetConflictB struct{ L *r115budgetConflict }
type r115budgetConflict struct {
	r115budgetConflictA
	r115budgetConflictB
	V int
}

type R115budgetShadowInner struct{ L, R *r115budgetShadow }
type r115budgetShadow struct {
	R115budgetShadowInner
	L *r115budgetShadow // shadows the promoted L: only this one is written
}

func TestR115budgetJSONNameConflictsAndShadowing(t *testing.T) {
	c := &r115budgetConflict{V: 1}
	for i := 0; i < 12; i++ {
		c = &r115budgetConflict{r115budgetConflictA: r115budgetConflictA{L: c}, r115budgetConflictB: r115budgetConflictB{L: c}}
	}
	if b, _ := json.Marshal(c); len(b) > 20 || JSONExceeds(c, 100) {
		t.Fatalf("conflicting embedded fields: %d bytes, exceeded %v: nothing is written", len(b), JSONExceeds(c, 100))
	}
	s := &r115budgetShadow{}
	for i := 0; i < 12; i++ {
		s = &r115budgetShadow{R115budgetShadowInner: R115budgetShadowInner{L: s, R: s}, L: s}
	}
	b, _ := json.Marshal(s)
	grows := len(b) > 1<<12
	if grows != JSONExceeds(s, 100) {
		t.Fatalf("shadowed promoted field: json %d bytes, exceeded %v", len(b), JSONExceeds(s, 100))
	}
}
