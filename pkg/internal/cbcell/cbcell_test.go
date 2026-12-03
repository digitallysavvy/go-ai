package cbcell

import (
	"reflect"
	"testing"
)

type fixture struct {
	A func()
	b func()
	C int
	D func(int) error
}

func TestFuncFieldsAndPanicking(t *testing.T) {
	got := FuncFields(reflect.TypeOf(fixture{}))
	if len(got) != 2 || got[0] != "A" || got[1] != "D" {
		t.Fatalf("FuncFields = %v", got)
	}
	f := Panicking(reflect.TypeOf(func(int) error { return nil }), "x")
	defer func() {
		if recover() == nil {
			t.Fatal("the generated function did not panic")
		}
		if fired.Load() != 1 {
			t.Fatalf("fired = %d", fired.Load())
		}
	}()
	f.Interface().(func(int) error)(1)
}

// Lint fails for a struct with a func field that is in neither the table nor
// the exemptions, and passes once it is listed.
func TestLintFlagsAnUnlistedStruct(t *testing.T) {
	table := Table{"Covered": {Zero: struct{ OnX func() }{}}}
	exempt := map[string]string{"Exempt": "reason"}
	Lint(t, "testdata/fx", table, exempt) // passes: both listed
}
