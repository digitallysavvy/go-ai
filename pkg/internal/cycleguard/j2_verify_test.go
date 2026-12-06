package cycleguard

import (
	"encoding/json"
	"testing"
)

type vPtrRecv struct{ X any }

func (*vPtrRecv) MarshalJSON() ([]byte, error) { return []byte(`"m"`), nil }

type vTextPtrRecv struct{ X any }

func (*vTextPtrRecv) MarshalText() ([]byte, error) { return []byte(`m`), nil }

type vHidden interface{}
type vWithHidden struct {
	vHidden
	A int
}
type vConflictA struct{ Dup any }
type vConflictB struct{ Dup any }
type vConflict struct {
	vConflictA
	vConflictB
}

func vSelf() any { p := new(any); *p = p; return p }

// FindJSONLoop reports every shape on which the Go 1.27 encoder recurses until
// the stack is exhausted (verifier probes, both toolchains).
func TestJ2VerifyFalseNegatives(t *testing.T) {
	long := vSelf()
	for i := 0; i < 10010; i++ {
		y := long
		long = &y
	}
	var deep any = vSelf()
	for i := 0; i < 990; i++ {
		var x any = []any{deep}
		for j := 0; j < 11; j++ {
			y := x
			x = &y
		}
		deep = x
	}
	for name, v := range map[string]any{
		"ptr-recv MarshalJSON held by value in a map": map[string]any{"m": vPtrRecv{X: vSelf()}},
		"ptr-recv MarshalJSON held by value in []any": []any{vPtrRecv{X: vSelf()}},
		"ptr-recv MarshalText held by value":          map[string]any{"m": vTextPtrRecv{X: vSelf()}},
		"loop after 10010 pointers":                   long,
		"loop at JSON depth 990 behind 11 ptrs/level": deep,
		"interface map key holding a loop":            map[any]int{vSelf(): 1},
		"pointer map key holding a loop":              map[*any]int{vSelf().(*any): 1},
	} {
		if err := FindJSONLoop(v); err == nil {
			t.Errorf("FALSE NEGATIVE %s: FindJSONLoop = nil", name)
		}
	}
}

// json.Marshal succeeds on both releases: no rejection.
func TestJ2VerifyFalsePositives(t *testing.T) {
	for name, v := range map[string]any{
		"unexported embedded interface (encoder ignores)": vWithHidden{vHidden: vSelf(), A: 1},
		"conflicting names (encoder drops both)":          vConflict{vConflictA{vSelf()}, vConflictB{vSelf()}},
	} {
		if _, err := json.Marshal(v); err != nil {
			t.Fatalf("%s: precondition: json.Marshal err %v", name, err)
		}
		if err := FindJSONLoop(v); err != nil {
			t.Errorf("FALSE POSITIVE %s: FindJSONLoop = %v", name, err)
		}
	}
}

// A JSON-shaped value (decoded JSON: map[string]any, []any, scalars) costs the
// check no allocation; one that holds itself, or shares each level twice, still
// goes through the walk.
func TestJ2JSONShapedValuesAreCheapAndStillChecked(t *testing.T) {
	v := map[string]any{"a": 1.0, "b": "x", "c": []any{"y", 2.0, map[string]any{"d": nil}}}
	if n := testing.AllocsPerRun(200, func() { _ = FindJSONLoop(v) }); n != 0 {
		t.Fatalf("FindJSONLoop allocates %v per call", n)
	}
	cyc := map[string]any{}
	cyc["self"] = cyc
	if err := FindJSONLoop(cyc); err == nil {
		t.Error("a map that holds itself passed")
	}
	var ladder any = map[string]any{"x": 1.0}
	for i := 0; i < 60; i++ {
		ladder = map[string]any{"a": ladder, "b": ladder}
	}
	if err := FindJSONLoop(ladder); err != nil {
		t.Errorf("a shared ladder: %v", err)
	}
	loop := map[string]any{"p": vSelf()}
	if err := FindJSONLoop(loop); err == nil {
		t.Error("a pointer loop inside a JSON-shaped map passed")
	}
}
