// Package kindsmatrix is the shared body of the per-package kind matrices
// (work item W4): every package's kinds_matrix_test.go registers its entries
// with adversarial.Register and calls Matrix and CloneNoAliasing from its
// TestAdversarialKinds / TestCloneNoAliasing.
//
// It is test support (imported only from _test.go files). It adds to the
// adversarial runner what a package matrix needs:
//
//   - Matrix runs every registered entry in a child process (adversarial.Run),
//     applies the entry's cycle policy (adversarial.Check) and compares the
//     outcome of every acyclic kind with the entry's reference golden
//     testdata/kinds/<entry>.golden.json.
//   - A golden file says which tree produced it ("reference": "4f4eb4625", or
//     "none: new since 4f4eb4625" when the function did not exist there and
//     the file pins the HEAD behavior). A difference from the reference that
//     is intended (a fixed defect) is listed in the package's Diffs table with
//     the reason; a listed kind that no longer differs fails as stale.
//   - CloneNoAliasing runs a clone function over every acyclic kind, scribbles
//     over everything reachable from the copy and requires the original to
//     marshal the same as before.
//
// Regenerating goldens: KINDS_GOLDEN_UPDATE=<reference label> rewrites every
// golden of the package under test (run it from a reference export);
// KINDS_GOLDEN_MISSING=<label> writes only the absent ones.
package kindsmatrix

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// Diffs lists, per entry name, the acyclic kinds whose outcome intentionally
// differs from the reference golden, with the reason (a fixed defect, see the
// round report).
type Diffs map[string]map[string]string

type golden struct {
	Reference string                         `json:"reference"`
	Kinds     map[string]adversarial.Outcome `json:"kinds"`
}

func goldenPath(entry string) string {
	return filepath.Join("testdata", "kinds", entry+".golden.json")
}

// Matrix runs every registered entry of the test binary (see the package
// comment). Entries named "selftest/..." are skipped.
func Matrix(t *testing.T, diffs Diffs) {
	t.Helper()
	n := 0
	for _, e := range adversarial.Entries() {
		if strings.HasPrefix(e.Name, "selftest/") {
			continue
		}
		n++
		t.Run(e.Name, func(t *testing.T) {
			t.Parallel()
			rep, err := adversarial.Run(e, adversarial.RunOptions{})
			if err != nil {
				t.Fatal(err)
			}
			adversarial.Check(t, e, rep)
			compareGolden(t, e, rep, diffs[e.Name])
		})
	}
	if n == 0 {
		t.Fatal("no adversarial entry registered in this package")
	}
}

func compareGolden(t *testing.T, e adversarial.Entry, rep *adversarial.Report, known map[string]string) {
	t.Helper()
	now := map[string]adversarial.Outcome{}
	for _, k := range e.KindsFor() {
		if k.Cyclic {
			continue
		}
		if o, ok := rep.Outcomes[k.Name]; ok {
			now[k.Name] = o
		}
	}
	path := goldenPath(e.Name)
	if label := os.Getenv("KINDS_GOLDEN_UPDATE"); label != "" {
		writeGolden(t, path, label, now)
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if label := os.Getenv("KINDS_GOLDEN_MISSING"); label != "" && os.IsNotExist(err) {
			writeGolden(t, path, label, now)
			return
		}
		t.Fatalf("%s: no reference golden %s (%v). Produce it from a 4f4eb4625 export with KINDS_GOLDEN_UPDATE=4f4eb4625 go test -run TestAdversarialKinds, or, for a function that did not exist there, KINDS_GOLDEN_MISSING=\"none: new since 4f4eb4625\"", e.Name, path, err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	for _, name := range sortedKeys(now) {
		want, ok := g.Kinds[name]
		if !ok {
			t.Errorf("%s: kind %q is not in %s (a kind added after the golden was made): regenerate the entry with KINDS_GOLDEN_UPDATE (only from the same reference tree) or add the line by hand", e.Name, name, path)
			continue
		}
		got := now[name]
		why, isKnown := known[name]
		if got == want {
			if isKnown {
				t.Errorf("%s: kind %q is listed as a known difference (%s) but equals the reference now; delete it from the Diffs table", e.Name, name, why)
			}
			continue
		}
		if isKnown {
			continue
		}
		t.Errorf("%s: acyclic kind %q differs from the reference %s (%s)\n  reference: %s\n  now:       %s\n  reproduce: adversarial.KindByName(%q).Build() through the entry; if the change is intended add the kind to this package's Diffs table with the reason", e.Name, name, g.Reference, path, show(want), show(got), name)
	}
	for _, name := range sortedKeys(g.Kinds) {
		if _, ok := now[name]; !ok {
			if _, isKind := adversarial.KindByName(name); isKind {
				if _, skipped := rep.Skipped[name]; skipped {
					continue
				}
			}
			t.Errorf("%s: golden %s has kind %q that this run did not produce (kind removed or renamed: kind names are append-only)", e.Name, path, name)
		}
	}
	for _, name := range sortedKeys(known) {
		if _, ok := now[name]; !ok {
			t.Errorf("%s: Diffs names kind %q, which is not an acyclic kind of this entry", e.Name, name)
		}
	}
}

func show(o adversarial.Outcome) string {
	b, _ := json.Marshal(o)
	if len(b) > 300 {
		return string(b[:300]) + "..."
	}
	return string(b)
}

func writeGolden(t *testing.T, path, label string, kinds map[string]adversarial.Outcome) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(golden{Reference: label, Kinds: kinds}, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// CloneNoAliasing runs clone on a fresh value of every acyclic kind that
// encoding/json can marshal, scribbles over everything reachable from the copy
// (deletes and replaces map entries, zeroes slice elements and pointees) and
// fails if the original no longer marshals to what it did before. accept
// restricts the kinds to the values the clone is documented to copy (nil: every
// kind; JSONDecoded: only what json.Unmarshal into any produces, for a clone
// that passes other types through by design). skip maps a kind name to the
// reason a copy may share structure with the source.
func CloneNoAliasing(t *testing.T, name string, clone func(v any) any, accept func(v any) bool, skip map[string]string) {
	t.Helper()
	ran := 0
	for _, k := range adversarial.AllKinds() {
		if k.Cyclic || k.Heavy || k.JSON != adversarial.VerdictOK {
			continue
		}
		if accept != nil && !accept(k.Build()) {
			continue
		}
		ran++
		if why, ok := skip[k.Name]; ok {
			t.Logf("%s: kind %q skipped: %s", name, k.Name, why)
			continue
		}
		t.Run(k.Name, func(t *testing.T) { checkAlias(t, name, k.Name, k.Build(), clone, deepLimit) })
	}
	if ran == 0 {
		t.Errorf("%s: no kind accepted; the accept predicate filters everything", name)
	}
}

// CloneNoAliasingValue is CloneNoAliasing for one caller-built value (a typed
// message slice filled by reflectfill, for example).
func CloneNoAliasingValue(t *testing.T, name string, build func() any, clone func(v any) any) {
	t.Helper()
	checkAlias(t, name, "value", build(), clone, deepLimit)
}

func checkAlias(t *testing.T, name, kind string, orig any, clone func(v any) any, limit int) {
	t.Helper()
	before, err := json.Marshal(orig)
	if err != nil {
		t.Skipf("kind does not marshal: %v", err)
	}
	cp := func() (c any) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("%s panicked on kind %q: %v", name, kind, r)
			}
		}()
		return clone(orig)
	}()
	scribble(reflect.ValueOf(&cp).Elem(), map[visit]bool{}, 0, limit)
	after, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("%s: the original no longer marshals after the copy was changed (%v): the copy shares structure with it (kind %q)", name, err, kind)
	}
	if string(before) != string(after) {
		t.Errorf("%s: changing the copy changed the original (kind %q): the copy aliases a map, slice or pointer of the source.\n  before: %.300s\n  after:  %.300s", name, kind, before, after)
	}
}

// CloneNoAliasingShallow is CloneNoAliasingValue for a clone that documents a
// one-level copy (a defensive copy of a slice or map header): only the
// outermost container of the copy is changed.
func CloneNoAliasingShallow(t *testing.T, name string, build func() any, clone func(v any) any) {
	t.Helper()
	checkAlias(t, name, "value", build(), clone, 0)
}

const deepLimit = 2000

// JSONDecoded reports whether v is built only from nil, bool, string, numbers,
// map[string]any and []any: the shapes json.Unmarshal into any produces.
func JSONDecoded(v any) bool {
	switch x := v.(type) {
	case nil, bool, string, float64, int, int64, json.Number:
		return true
	case map[string]any:
		for _, e := range x {
			if !JSONDecoded(e) {
				return false
			}
		}
		return true
	case []any:
		for _, e := range x {
			if !JSONDecoded(e) {
				return false
			}
		}
		return true
	}
	return false
}

// MapsAndSlices reports whether v is built only from maps, slices and scalar
// values (any element type): no struct, pointer, func or chan anywhere. It is
// the accept predicate for a clone that copies maps and slices of any element
// type and returns every other value as it is.
func MapsAndSlices(v any) bool { return mapsAndSlices(reflect.ValueOf(v), 0) }

func mapsAndSlices(rv reflect.Value, depth int) bool {
	if !rv.IsValid() || depth > 100000 {
		return true
	}
	switch rv.Kind() {
	case reflect.Interface:
		return rv.IsNil() || mapsAndSlices(rv.Elem(), depth+1)
	case reflect.Map:
		it := rv.MapRange()
		for it.Next() {
			if !mapsAndSlices(it.Key(), depth+1) || !mapsAndSlices(it.Value(), depth+1) {
				return false
			}
		}
		return true
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			if !mapsAndSlices(rv.Index(i), depth+1) {
				return false
			}
		}
		return true
	case reflect.Struct, reflect.Pointer, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return false
	}
	return true
}

type visit struct {
	p uintptr
	t reflect.Type
}

// scribble mutates, in place, every map, slice and pointee reachable from v.
func scribble(v reflect.Value, seen map[visit]bool, depth, limit int) {
	if depth > limit || !v.IsValid() {
		return
	}
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			scribble(v.Elem(), seen, depth, limit)
		}
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		key := visit{v.Pointer(), v.Type()}
		if seen[key] {
			return
		}
		seen[key] = true
		scribble(v.Elem(), seen, depth+1, limit)
		if v.Elem().CanSet() {
			v.Elem().Set(reflect.Zero(v.Elem().Type()))
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		key := visit{v.Pointer(), v.Type()}
		if seen[key] {
			return
		}
		seen[key] = true
		for _, k := range v.MapKeys() {
			ev := v.MapIndex(k)
			// Map values are not addressable: mutate through a copy that is
			// stored back (reference values share their target either way).
			cp := reflect.New(ev.Type()).Elem()
			cp.Set(ev)
			scribble(cp, seen, depth+1, limit)
			v.SetMapIndex(k, cp)
		}
		for _, k := range v.MapKeys() {
			v.SetMapIndex(k, reflect.Value{})
		}
	case reflect.Slice:
		if v.IsNil() {
			return
		}
		key := visit{v.Pointer(), v.Type()}
		if seen[key] {
			return
		}
		seen[key] = true
		for i := 0; i < v.Len(); i++ {
			scribble(v.Index(i), seen, depth+1, limit)
			if v.Index(i).CanSet() {
				v.Index(i).Set(reflect.Zero(v.Index(i).Type()))
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				scribble(v.Field(i), seen, depth+1, limit)
			}
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			scribble(v.Index(i), seen, depth+1, limit)
		}
	}
}
