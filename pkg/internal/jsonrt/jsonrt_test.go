package jsonrt

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestEveryMarshalerRowHasARoundTripCase fails while any marshalers.tsv row is
// still "uncovered:W11c": a new type with MarshalJSON / UnmarshalJSON is first
// reported by TestRegistryMarshalers (it prints the row to add); this test then
// refuses the placeholder, so the type cannot be merged without a round-trip
// case (Run checks the case table against the rows that name it).
func TestEveryMarshalerRowHasARoundTripCase(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "pkg", "internal", "registrylint", "marshalers.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ln := range strings.Split(string(b), "\n") {
		cols := strings.Split(ln, "\t")
		if strings.HasPrefix(ln, "#") || len(cols) < 3 || cols[2] != "uncovered:W11c" {
			continue
		}
		pkg := cols[0][:strings.LastIndex(cols[0], ".")]
		typ := cols[0][strings.LastIndex(cols[0], ".")+1:]
		t.Errorf("%s has no JSON round-trip case. In %s/roundtrip_test.go (create it from pkg/provider/types/roundtrip_test.go if missing) add\n\tjsonrt.Case{Key: %q, Type: reflect.TypeFor[%s]()}\nto the table passed to jsonrt.Run(t, %q, ...), run JSONRT_UPDATE=1 go test ./%s -run TestJSONRoundTripAllTypes, review testdata/roundtrip/golden.txt, and set the row's covered_by column to %s:TestJSONRoundTripAllTypes. A type that cannot round trip gets OneWay (with the reason) or Known (defect id in cr-th-L.md), never silence.", cols[0], pkg, cols[0], typ, pkg, pkg, pkg)
	}
}

func TestSameJSONIgnoresKeyOrderOnly(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{`{"a":1,"b":[1,2]}`, `{"b":[1,2],"a":1}`, true},
		{`{"a":1}`, `{"a":2}`, false},
		{`{"a":null}`, `{}`, false},
		{`{"a":[]}`, `{"a":null}`, false},
		{`{"a":1.0}`, `{"a":1}`, false}, // numbers compare as written
	} {
		if got := sameJSON([]byte(tc.a), []byte(tc.b)); got != tc.want {
			t.Errorf("sameJSON(%s, %s) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

// TestR111rtfixMarkerNumberingStable: marker names follow sorted map keys, not
// map iteration order, so Discriminator runs number the same leaf identically.
func TestR111rtfixMarkerNumberingStable(t *testing.T) {
	build := func() map[string]any {
		m := map[string]any{}
		for _, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
			if k < "e" {
				m[k] = "x"
			} else {
				m[k] = 1.5
			}
		}
		return m
	}
	number := func() string {
		v := build()
		mk := &marker{byField: map[string][]string{}}
		mk.field = "F"
		mk.walk(reflect.ValueOf(&v).Elem())
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var sb strings.Builder
		for _, k := range keys {
			sb.WriteString(k + "=" + fmt.Sprint(v[k]) + ";")
		}
		return sb.String()
	}
	want := number()
	for i := 0; i < 100; i++ {
		if got := number(); got != want {
			t.Fatalf("run %d: numbering changed:\n%s\n%s", i, got, want)
		}
	}
}

type goldenRec struct{ msgs []string }

func (r *goldenRec) Helper()        {}
func (r *goldenRec) Fatal(a ...any) { r.msgs = append(r.msgs, fmt.Sprint(a...)); panic("fatal") }
func (r *goldenRec) Fatalf(f string, a ...any) {
	r.msgs = append(r.msgs, fmt.Sprintf(f, a...))
	panic("fatal")
}
func (r *goldenRec) Errorf(f string, a ...any) { r.msgs = append(r.msgs, fmt.Sprintf(f, a...)) }
func (r *goldenRec) failed(f func(t goldenT)) (failed bool) {
	defer func() {
		if recover() != nil {
			failed = true
		}
		failed = failed || len(r.msgs) > 0
	}()
	f(r)
	return false
}

// Vacuity (R111): no case, a missing golden and an empty golden all fail.
func TestVacuityNoCasesMissingOrEmptyGoldenFail(t *testing.T) {
	if err := requireCases(nil); err == nil {
		t.Fatal("no case passed")
	}
	if err := requireCases([]Case{{Key: "p.T"}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	got := map[string]string{"p.T": "{}\n"}
	if !(&goldenRec{}).failed(func(g goldenT) { compareGolden(g, filepath.Join(dir, "absent.txt"), got) }) {
		t.Fatal("a missing golden passed")
	}
	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !(&goldenRec{}).failed(func(g goldenT) { compareGolden(g, empty, got) }) {
		t.Fatal("an empty golden passed")
	}
	if !(&goldenRec{}).failed(func(g goldenT) { compareGolden(g, empty, map[string]string{}) }) {
		t.Fatal("an empty golden and no case passed")
	}
	ok := filepath.Join(dir, "ok.txt")
	if err := os.WriteFile(ok, []byte("== p.T\n{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if (&goldenRec{}).failed(func(g goldenT) { compareGolden(g, ok, got) }) {
		t.Fatal("a matching golden failed")
	}
	if !(&goldenRec{}).failed(func(g goldenT) { compareGolden(g, ok, map[string]string{"p.T": "{\"x\":1}\n"}) }) {
		t.Fatal("a differing golden passed")
	}
}
