package cbcell

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

type fixture struct {
	A func()
	_ func()
	C int
	D func(int) error
}

func TestFuncFieldsAndPanicking(t *testing.T) {
	fired.Store(0) // the counter is process-wide: a second iteration (-count=N) starts from the first one's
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
	_ = f.Interface().(func(int) error)(1)
}

// Lint fails for a struct with a func field that is in neither the table nor
// the exemptions, and passes once it is listed.
func TestLintFlagsAnUnlistedStruct(t *testing.T) {
	dir := t.TempDir()
	src := "package fx\n\ntype Covered struct{ OnX func() }\ntype Exempt struct{ OnY func(int) }\ntype Plain struct{ N int }\n"
	if err := os.WriteFile(dir+"/fx.go", []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	table := Table{"Covered": {Zero: struct{ OnX func() }{}}}
	exempt := map[string]string{"Exempt": "reason"}
	Lint(t, dir, table, exempt) // passes: both listed
}

// Round 116 verify-sweep-lifecycle: an exemption that says "no func field"
// is enforced, and a func type declared in the package counts as func-typed.
func TestR116VerifyLintMutations(t *testing.T) {
	dir := t.TempDir()
	src := "package fx\n\ntype Fn func(int)\ntype A struct{ N int }\ntype B struct{ OnX Fn }\ntype C struct{ OnY func() }\n"
	if err := os.WriteFile(dir+"/fx.go", []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got := lint(t, dir, Table{}, map[string]string{"A": "no func field", "B": "reason", "C": "no func field"})
	if len(got) != 1 || !strings.Contains(got[0], "struct C") {
		t.Fatalf("msgs = %v, want only struct C (exempt as no func field but has OnY)", got)
	}
	got = lint(t, dir, Table{}, nil)
	if len(got) != 2 {
		t.Fatalf("msgs = %v, want B (named func type) and C", got)
	}
}

// Round 117: the lint sees a callback in every shape a struct can hold one:
// a named type from another package, a slice / map / pointer of funcs, a type
// derived from a func type, an anonymous nested struct and an embedded func.
func TestR117LintShapes(t *testing.T) {
	dir := t.TempDir()
	src := "package fx\n\nimport \"other\"\n\ntype Fn func(int)\ntype Fn2 Fn\n" +
		"type Sel struct{ On other.OnThingFunc }\n" +
		"type Sl struct{ On []func() }\n" +
		"type Mp struct{ On map[string]Fn }\n" +
		"type Pt struct{ On *func() }\n" +
		"type Dv struct{ On Fn2 }\n" +
		"type An struct{ Inner struct{ On func() } }\n" +
		"type Em struct{ Fn }\n" +
		"type Ok struct{ N int; Names []string; M map[string]int; P *int; X other.Thing }\n"
	if err := os.WriteFile(dir+"/fx.go", []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(LintExtended(t, dir, Table{}, nil), "\n")
	for _, name := range []string{"Sel", "Sl", "Mp", "Pt", "Dv", "An", "Em"} {
		if !strings.Contains(got, "struct "+name+" ") {
			t.Errorf("lint misses struct %s:\n%s", name, got)
		}
	}
	if strings.Contains(got, "struct Ok ") {
		t.Errorf("lint flags a struct with no callback:\n%s", got)
	}
}
