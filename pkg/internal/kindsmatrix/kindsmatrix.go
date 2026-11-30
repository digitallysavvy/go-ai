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
//   - AliasCheck runs a clone function over every acyclic kind, scribbles
//     over everything reachable from the copy and requires the original to
//     marshal the same as before.
//
// Regenerating goldens: KINDS_GOLDEN_UPDATE=<reference label> rewrites every
// golden of the package under test (run it from a reference export);
// KINDS_GOLDEN_MISSING=<label> writes only the absent ones.
package kindsmatrix

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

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

// ErrorOnGroups is an Entry.Check for a function that reports a cycle as an
// error only for some shapes (the others are leaves for it: a pointer or a
// marshaler is left to the encoder that follows): a cyclic kind of one of the
// groups must produce an error.
func ErrorOnGroups(groups ...string) func(k adversarial.Kind, o adversarial.Outcome) error {
	return func(k adversarial.Kind, o adversarial.Outcome) error {
		if !k.Cyclic || o.Err != "" {
			return nil
		}
		for _, g := range groups {
			if k.Group == g {
				return fmt.Errorf("cyclic kind of group %q returned no error (result %.100q); the function must report a value that contains itself", g, o.Out)
			}
		}
		return nil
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

// PastMaxDepth is the skip table of a clone documented to keep the caller's own
// value once the value is nested past cycleguard.MaxDepth (10000 levels,
// counting the wrapper an entry puts around the kind): the 10k-level slice
// chain inside a one-level wrapper.
var PastMaxDepth = map[string]string{
	"deep-chain-slice-10k": "documented: past cycleguard.MaxDepth (with the wrapper level) the copy keeps the caller's own value",
}

// costly kinds are left out of the alias check: they test depth and sharing
// cost (the matrix covers them), not aliasing, and each takes tenths of a
// second per clone function.
var costly = map[string]bool{"deep-chain-map-20k": true, "deep-chain-ptr-10k": true, "shared-dag-ladder-14": true}

// AliasCheck runs clone on a fresh value of every acyclic kind that
// encoding/json can marshal, scribbles over everything reachable from the copy
// (deletes and replaces map entries, zeroes slice elements and pointees) and
// fails if the original no longer marshals to what it did before. accept
// restricts the kinds to the values the clone is documented to copy (nil: every
// kind; JSONDecoded: only what json.Unmarshal into any produces, for a clone
// that passes other types through by design). skip maps a kind name to the
// reason a copy may share structure with the source.
func AliasCheck(t *testing.T, name string, clone func(v any) any, accept func(v any) bool, skip map[string]string) {
	t.Helper()
	ran := 0
	for _, k := range adversarial.AllKinds() {
		if k.Cyclic || k.Heavy || costly[k.Name] || k.JSON != adversarial.VerdictOK {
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

// KnownDefectHang is a named skip for a defect found by the matrix that cannot
// be a kind of an entry (a type-level or non-walker loop). It skips with the
// defect id unless TH_RUN_KNOWN_DEFECTS is set; with it, f must return within
// five seconds or the test fails by name (the goroutine of a hang keeps
// spinning until the test binary exits, so run it alone). Delete the skip when
// the defect is fixed.
func KnownDefectHang(t *testing.T, id string, f func()) {
	t.Helper()
	if os.Getenv("TH_RUN_KNOWN_DEFECTS") == "" {
		t.Skipf("known defect: %s, see cr-th-H1.md (set TH_RUN_KNOWN_DEFECTS=1 to run the repro)", id)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: the call did not return within 5 s (hang)", id)
	}
}

// AliasCheckValue is CloneNoAliasing for one caller-built value (a typed
// message slice filled by reflectfill, for example).
func AliasCheckValue(t *testing.T, name string, build func() any, clone func(v any) any) {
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
	scribble(reflect.ValueOf(&cp).Elem(), limit)
	after, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("%s: the original no longer marshals after the copy was changed (%v): the copy shares structure with it (kind %q)", name, err, kind)
	}
	if string(before) != string(after) {
		t.Errorf("%s: changing the copy changed the original (kind %q): the copy aliases a map, slice or pointer of the source.\n  before: %.300s\n  after:  %.300s", name, kind, before, after)
	}
}

// AliasCheckShallow is AliasCheckValue for a clone that documents a
// one-level copy (a defensive copy of a slice or map header): only the
// outermost container of the copy is changed.
func AliasCheckShallow(t *testing.T, name string, build func() any, clone func(v any) any) {
	t.Helper()
	checkAlias(t, name, "value", build(), clone, 0)
}

const deepLimit = 1 << 20

// JSONDecoded reports whether v is built only from nil, bool, string, numbers,
// map[string]any and []any: the shapes json.Unmarshal into any produces.
// (Iterative: the package keeps no recursive function over caller values, so
// the walker registry has nothing to list here.)
func JSONDecoded(v any) bool {
	stack := []any{v}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch x := cur.(type) {
		case nil, bool, string, float64, int, int64, json.Number:
		case map[string]any:
			for _, e := range x {
				stack = append(stack, e)
			}
		case []any:
			stack = append(stack, x...)
		default:
			return false
		}
	}
	return true
}

// MapsAndSlices reports whether v is built only from maps, slices and scalar
// values (any element type): no struct, pointer, func or chan anywhere. It is
// the accept predicate for a clone that copies maps and slices of any element
// type and returns every other value as it is.
func MapsAndSlices(v any) bool {
	stack := []reflect.Value{reflect.ValueOf(v)}
	for len(stack) > 0 {
		rv := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !rv.IsValid() {
			continue
		}
		switch rv.Kind() {
		case reflect.Interface:
			if !rv.IsNil() {
				stack = append(stack, rv.Elem())
			}
		case reflect.Map:
			it := rv.MapRange()
			for it.Next() {
				stack = append(stack, it.Key(), it.Value())
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < rv.Len(); i++ {
				stack = append(stack, rv.Index(i))
			}
		case reflect.Struct, reflect.Pointer, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			return false
		}
	}
	return true
}

type visit struct {
	p uintptr
	t reflect.Type
}

type scribbleItem struct {
	v     reflect.Value
	depth int
}

// scribble mutates, in place, every map, slice and pointee reachable from v
// down to limit container levels: map keys are deleted, slice elements and
// pointees set to zero, children before their parents (reverse discovery
// order). Iterative on purpose (see JSONDecoded).
func scribble(root reflect.Value, limit int) {
	seen := map[visit]bool{}
	stack := []scribbleItem{{root, 0}}
	var order []reflect.Value
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		v, depth := it.v, it.depth
		if depth > limit || !v.IsValid() {
			continue
		}
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				stack = append(stack, scribbleItem{v.Elem(), depth})
			}
		case reflect.Pointer:
			if v.IsNil() || seen[visit{v.Pointer(), v.Type()}] {
				continue
			}
			seen[visit{v.Pointer(), v.Type()}] = true
			order = append(order, v)
			stack = append(stack, scribbleItem{v.Elem(), depth + 1})
		case reflect.Map:
			if v.IsNil() || seen[visit{v.Pointer(), v.Type()}] {
				continue
			}
			seen[visit{v.Pointer(), v.Type()}] = true
			order = append(order, v)
			for _, k := range v.MapKeys() {
				ev := v.MapIndex(k)
				cp := reflect.New(ev.Type()).Elem()
				cp.Set(ev)
				stack = append(stack, scribbleItem{cp, depth + 1})
			}
		case reflect.Slice:
			if v.IsNil() || seen[visit{v.Pointer(), v.Type()}] {
				continue
			}
			seen[visit{v.Pointer(), v.Type()}] = true
			order = append(order, v)
			for i := 0; i < v.Len(); i++ {
				stack = append(stack, scribbleItem{v.Index(i), depth + 1})
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					stack = append(stack, scribbleItem{v.Field(i), depth + 1})
				}
			}
		case reflect.Array:
			for i := 0; i < v.Len(); i++ {
				stack = append(stack, scribbleItem{v.Index(i), depth + 1})
			}
		}
	}
	for i := len(order) - 1; i >= 0; i-- {
		v := order[i]
		switch v.Kind() {
		case reflect.Pointer:
			if v.Elem().CanSet() {
				v.Elem().Set(reflect.Zero(v.Elem().Type()))
			}
		case reflect.Map:
			for _, k := range v.MapKeys() {
				v.SetMapIndex(k, reflect.Value{})
			}
		case reflect.Slice:
			for j := 0; j < v.Len(); j++ {
				if v.Index(j).CanSet() {
					v.Index(j).Set(reflect.Zero(v.Index(j).Type()))
				}
			}
		}
	}
}
