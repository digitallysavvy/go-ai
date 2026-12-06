package ptrloop

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type namedPtr *namedPtr

type node struct {
	Next *node
	Any  any
}

type n2 struct{ A, B any }

func boxedLadder(bottom any) any {
	b := bottom
	for range 60 {
		b = n2{b, b}
	}
	return b
}

type marshalerLoop struct{ Self *marshalerLoop }

func (m *marshalerLoop) MarshalJSON() ([]byte, error) { return []byte(`"m"`), nil }

func selfAny() any {
	p := new(any)
	*p = p
	return p
}

func selfNamed() any {
	var p namedPtr
	p = namedPtr(&p)
	return p
}

// two pointers that reach each other through interfaces.
func ring() any {
	a, b := new(any), new(any)
	*a, *b = b, a
	return a
}

func TestFindsPointerLoops(t *testing.T) {
	for name, v := range map[string]any{
		"self *any":       selfAny(),
		"type P *P":       selfNamed(),
		"ring":            ring(),
		"in a map":        map[string]any{"a": []any{map[string]any{"b": selfAny()}}},
		"in a struct":     struct{ X any }{selfAny()},
		"in a slice":      []any{1, "x", selfNamed()},
		"typed container": map[string][]*any{"k": {selfAny().(*any)}},
	} {
		err := Find(v)
		var u *json.UnsupportedValueError
		if !errors.As(err, &u) || !strings.HasPrefix(u.Str, "encountered a cycle via ") {
			t.Errorf("%s: Find = %v, want an UnsupportedValueError 'encountered a cycle via ...'", name, err)
		}
	}
}

// A pointer loop at the bottom of a value that shares each level twice is
// found without walking every path.
func TestFindsALoopBelowASharedLadder(t *testing.T) {
	done := make(chan error, 1)
	go func() { done <- Find(boxedLadder(selfAny())) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Find = nil")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Find did not return")
	}
}

func TestLeavesTheRestToTheEncoder(t *testing.T) {
	back := &node{}
	back.Next = back // through a struct: the encoder's depth check ends it
	cyc := map[string]any{}
	cyc["self"] = cyc
	shared := map[string]any{"x": 1.0}
	var ladder any = shared
	for range 60 {
		ladder = map[string]any{"a": ladder, "b": ladder}
	}
	for name, v := range map[string]any{
		"nil":                 nil,
		"scalars":             []any{1, "a", 2.5, true, nil},
		"struct back pointer": back,
		"map holding itself":  cyc,
		"shared ladder":       ladder,
		"marshaler":           &marshalerLoop{Self: &marshalerLoop{}},
		"nil pointer":         (*node)(nil),
		"json.Number":         json.Number("1"),
		"bytes":               []byte("abc"),
	} {
		done := make(chan error, 1)
		go func() { done <- Find(v) }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: Find = %v, want nil", name, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: Find did not return", name)
		}
	}
}

// An ordinary JSON-shaped value costs no allocation to check.
func TestJSONShapedValueIsAllocationFree(t *testing.T) {
	v := map[string]any{"a": 1.0, "b": "x", "c": []any{"y", 2.0, map[string]any{"d": nil}}}
	if n := testing.AllocsPerRun(200, func() { _ = Find(v) }); n != 0 {
		t.Fatalf("Find allocates %v per call", n)
	}
}
