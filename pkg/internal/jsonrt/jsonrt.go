// Package jsonrt is the shared engine of the W11c JSON round-trip tests. Each
// package that holds a type with a custom MarshalJSON / UnmarshalJSON (rows of
// pkg/internal/registrylint/marshalers.tsv) has a roundtrip_test.go that lists
// the type as a Case and calls Run. Test-only: import it from _test.go files.
//
// For every case Run checks, with a value built by reflectfill:
//   - Unmarshal(Marshal(x)) equals x, for the filled value, the zero value, and
//     the filled value with each field zeroed in turn (optional fields absent);
//   - Marshal is deterministic (repeated calls give the same bytes);
//   - the marshaled bytes match a golden file (testdata/roundtrip/<name>.golden),
//     which also pins one-way types (OneWay set) that cannot round trip;
//   - what Unmarshal does with an unknown member and with a differently-cased
//     key is recorded in the same golden, so a change is a visible diff.
//
// Regenerate goldens with JSONRT_UPDATE=1 go test ./<pkg> -run TestJSONRoundTripAllTypes.
package jsonrt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/reflectfill"
)

// Case is one registered marshaler type.
type Case struct {
	// Key is the marshalers.tsv key, "pkg/dir.TypeName".
	Key  string
	Type reflect.Type
	// OneWay, when set, says why Unmarshal(Marshal(x)) is not x by design; the
	// round trip is replaced by the golden of Marshal(x).
	OneWay string
	// Skip, when set, is a known defect: the round trip is not run.
	Skip string
	// Config tunes the filler (for example Skip of a field that cannot round trip).
	Config reflectfill.Config
	// Make, when set, builds the filled value (a pointer to the type) instead of
	// reflectfill; use it when the filler cannot build a valid value (interface
	// fields, values with cross-field rules). The per-field "absent" variants
	// are skipped then, except those listed in Absent.
	Make func() any
	// Fix, when set, adjusts the value built by reflectfill (a pointer to the
	// type) before it is marshaled, for cross-field rules such as "this string
	// must be an ISO datetime". It runs again after a field is zeroed, so write it to repair only invalid values (if x.T != "" ...).
	Fix func(any)
	// New, when set, builds the empty value that Unmarshal decodes into (a
	// pointer to the type), for types that need a target set up first.
	New func() any
	// WireIn lists wire documents the (one-way, decode-only) type must accept;
	// each is decoded and re-marshaled with the default encoder and the result
	// is pinned in the golden file.
	WireIn []string
	// NoZero, when set, says why the zero value is not valid input for the
	// decoder (a documented validation rule, e.g. "id must be non-empty"); the
	// zero variant is not run.
	NoZero string
	// Required lists Go field names the decoder documents as required; their
	// "absent" variant is not run.
	Required []string
	// Known maps a variant ("filled", "zero", "field <Name> absent") that fails
	// today to the defect id in cr-th-L.md. The variant is not asserted; the
	// case ends as a named skip. A listed variant that passes fails the test
	// (remove the entry).
	Known map[string]string
}

// Run runs every case as a subtest and checks that the cases and the rows of
// marshalers.tsv that name this test (pkgDir:TestJSONRoundTripAllTypes) agree.
func Run(t *testing.T, pkgDir string, cases []Case) {
	t.Helper()
	root := repoRoot(t)
	checkRows(t, root, pkgDir, cases)
	golden := filepath.Join("testdata", "roundtrip", "golden.txt")
	got := map[string]string{}
	for _, c := range cases {
		c := c
		t.Run(shortName(c.Key), func(t *testing.T) {
			g, skip := runCase(t, c)
			got[c.Key] = g
			if skip != "" {
				t.Skip(skip)
			}
		})
	}
	compareGolden(t, golden, got)
}

func shortName(key string) string { return key[strings.LastIndex(key, ".")+1:] }

func repoRoot(t *testing.T) string {
	t.Helper()
	d, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		p := filepath.Dir(d)
		if p == d {
			t.Fatal("go.mod not found above the test directory")
		}
		d = p
	}
}

func checkRows(t *testing.T, root, pkgDir string, cases []Case) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "pkg", "internal", "registrylint", "marshalers.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	want := pkgDir + ":TestJSONRoundTripAllTypes"
	rows := map[string]bool{}
	for _, ln := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(ln, "#") {
			continue
		}
		cols := strings.Split(ln, "\t")
		if len(cols) < 3 || !strings.Contains(","+cols[2]+",", ","+want+",") {
			continue
		}
		rows[cols[0]] = true
	}
	have := map[string]bool{}
	for _, c := range cases {
		have[c.Key] = true
		if !rows[c.Key] {
			t.Errorf("case %s has no marshalers.tsv row naming %s: set that row's covered_by column to %s", c.Key, want, want)
		}
	}
	var missing []string
	for k := range rows {
		if !have[k] {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	for _, k := range missing {
		t.Errorf("marshalers.tsv row %s says it is covered by %s but the case table has no entry: add jsonrt.Case{Key: %q, Type: reflect.TypeFor[%s]()} to the cases in %s/roundtrip_test.go", k, want, k, shortName(k), pkgDir)
	}
}

func fill(c Case, seed int64) reflect.Value {
	cfg := c.Config
	cfg.Seed = seed
	v := reflectfill.Fill(c.Type, cfg)
	if c.Fix != nil {
		p := reflect.New(c.Type)
		p.Elem().Set(v)
		c.Fix(p.Interface())
		v = p.Elem()
	}
	return v
}

func runCase(t *testing.T, c Case) (string, string) {
	t.Helper()
	repro := fmt.Sprintf("(%s; run: go test ./%s -run 'TestJSONRoundTripAllTypes/%s' -v)", c.Key, filepath.ToSlash(pkgOf(c.Key)), shortName(c.Key))
	xp := reflect.New(c.Type)
	if c.Make != nil {
		xp.Elem().Set(reflect.ValueOf(c.Make()).Elem())
	} else {
		xp.Elem().Set(fill(c, 1))
	}
	b1, err := json.Marshal(xp.Interface())
	if err != nil {
		t.Fatalf("Marshal(filled %s) failed: %v %s", c.Type, err, repro)
	}
	// Determinism (repeat enough times to see map iteration order effects).
	for i := 0; i < 20; i++ {
		b2, err := json.Marshal(xp.Interface())
		if err != nil || !bytes.Equal(b1, b2) {
			t.Fatalf("Marshal(%s) is not deterministic:\n%s\n%s\nerr=%v %s", c.Type, b1, b2, err, repro)
		}
	}
	// The same value rebuilt gives the same bytes (no hidden state).
	y := reflect.New(c.Type)
	y.Elem().Set(xp.Elem())
	if b3, _ := json.Marshal(y.Interface()); !bytes.Equal(b1, b3) {
		t.Fatalf("Marshal of two equal %s values differs:\n%s\n%s %s", c.Type, b1, b3, repro)
	}
	var norm, known []string
	seen := map[string]bool{}
	variant := func(what string, x reflect.Value, b []byte) {
		if c.Skip != "" || c.OneWay != "" {
			return
		}
		before := t.Failed()
		if id, isKnown := c.Known[what]; isKnown {
			seen[what] = true
			if !probe(c, x, b) {
				known = append(known, what+" ("+id+")")
				return
			}
			t.Errorf("%s [%s]: listed as known defect %s but it round-trips now: remove it from Known %s", c.Type, what, id, repro)
			return
		}
		if !roundTrip(t, c, what, x, b, repro) && !before {
			norm = append(norm, strings.TrimSuffix(strings.Replace(what, "field ", "-", 1), " absent"))
		}
	}
	variant("filled", xp, b1)
	if c.Skip == "" && c.OneWay == "" {
		z := reflect.New(c.Type)
		zb, err := json.Marshal(z.Interface())
		if err != nil {
			t.Fatalf("Marshal(zero %s) failed: %v %s", c.Type, err, repro)
		}
		if c.NoZero == "" {
			variant("zero", z, zb)
		}
		if c.Type.Kind() == reflect.Struct && c.Make == nil {
			for _, f := range reflectfill.Fields(c.Type) {
				if slices.Contains(c.Required, f.Path) {
					continue
				}
				p := reflect.New(c.Type)
				p.Elem().Set(fill(c, 1))
				fv := p.Elem().FieldByIndex(f.Index)
				fv.Set(reflect.Zero(fv.Type()))
				if c.Fix != nil {
					c.Fix(p.Interface())
				}
				pb, err := json.Marshal(p.Interface())
				if err != nil {
					t.Fatalf("Marshal(%s with %s absent) failed: %v %s", c.Type, f.Path, err, repro)
				}
				variant("field "+f.Path+" absent", p, pb)
			}
		}
	}
	for k, id := range c.Known {
		if !seen[k] && c.Skip == "" && c.OneWay == "" {
			t.Errorf("%s: Known lists variant %q (%s) that does not exist; variants: filled, zero, field <GoName> absent %s", c.Type, k, id, repro)
		}
	}
	skip := ""
	if len(known) > 0 {
		sort.Strings(known)
		skip = "known defect, see cr-th-L.md: " + strings.Join(known, "; ")
	}
	if c.Skip != "" {
		skip = "known defect, see cr-th-L.md: " + c.Skip
	}
	return describe(c, xp, b1, norm), skip
}

func newValue(c Case) reflect.Value {
	if c.New != nil {
		return reflect.ValueOf(c.New())
	}
	return reflect.New(c.Type)
}

// sameJSON compares two documents as values: member order does not matter
// (round trips through a map or a typed struct may reorder keys).
func sameJSON(a, b []byte) bool {
	var x, y any
	da, db := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	da.UseNumber()
	db.UseNumber()
	if da.Decode(&x) != nil || db.Decode(&y) != nil {
		return bytes.Equal(a, b)
	}
	return reflect.DeepEqual(x, y)
}

// probe reports whether x round-trips (JSON fixed point) without reporting.
func probe(c Case, x reflect.Value, b []byte) bool {
	y := newValue(c)
	if json.Unmarshal(b, y.Interface()) != nil {
		return false
	}
	b2, err := json.Marshal(y.Interface())
	return err == nil && sameJSON(b, b2)
}

func pkgOf(key string) string { return key[:strings.LastIndex(key, ".")] }

// roundTrip decodes b and requires the JSON to be a fixed point: Marshal of the
// decoded value gives b again. Go-level equality (DeepEqual with x) is reported
// through the return value: false means the type normalises (two Go fields feed
// one JSON member, a nil slice comes back empty, ...) without changing JSON.
func roundTrip(t *testing.T, c Case, what string, x reflect.Value, b []byte, repro string) bool {
	t.Helper()
	if t.Failed() { // one failure per case is enough to name the defect
		return true
	}
	y := newValue(c)
	if err := json.Unmarshal(b, y.Interface()); err != nil {
		t.Errorf("%s [%s]: Unmarshal(Marshal(x)) failed: %v\njson: %s\n%s", c.Type, what, err, trunc(b), repro)
		return true
	}
	b2, err := json.Marshal(y.Interface())
	if err != nil || !sameJSON(b, b2) {
		i := 0
		for i < len(b) && i < len(b2) && b[i] == b2[i] {
			i++
		}
		lo := max(0, i-60)
		t.Errorf("%s [%s]: Marshal(Unmarshal(Marshal(x))) != Marshal(x), data lost or altered (err=%v)\nfirst difference at byte %d\nwant json: ...%s\n got json: ...%s\n%s", c.Type, what, err, i, trunc(b[lo:min(len(b), i+200)]), trunc(b2[lo:min(len(b2), i+200)]), repro)
		return true
	}
	return reflect.DeepEqual(x.Interface(), y.Interface())
}

func trunc(b []byte) string {
	if len(b) > 600 {
		return string(b[:600]) + "..."
	}
	return string(b)
}

// describe builds the golden entry: marshaled bytes, unknown-member behavior
// and key-case behavior.
func describe(c Case, x reflect.Value, b []byte, norm []string) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("json: %s\n", b))
	switch {
	case c.Skip != "":
		sb.WriteString("goequal: skipped (known defect)\n")
	case c.OneWay != "":
		sb.WriteString("goequal: one-way (" + c.OneWay + ")\n")
	case len(norm) == 0:
		sb.WriteString("goequal: yes\n")
	default:
		sb.WriteString("goequal: normalised in " + strings.Join(norm, ",") + "\n")
	}
	for i, in := range c.WireIn {
		w := newValue(c)
		if err := json.Unmarshal([]byte(in), w.Interface()); err != nil {
			sb.WriteString(fmt.Sprintf("wire[%d]: %s => error: %v\n", i, in, err))
			continue
		}
		out, err := json.Marshal(w.Interface())
		sb.WriteString(fmt.Sprintf("wire[%d]: %s => %s (err=%v)\n", i, in, out, err))
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(b, &obj) != nil || obj == nil {
		sb.WriteString("unknown: n/a (not an object)\nkeycase: n/a\n")
		return sb.String()
	}
	// Unknown member.
	obj2 := map[string]json.RawMessage{}
	for k, v := range obj {
		obj2[k] = v
	}
	obj2["zzUnknownMember"] = json.RawMessage(`1`)
	ub, _ := json.Marshal(obj2)
	y := newValue(c)
	if err := json.Unmarshal(ub, y.Interface()); err != nil {
		sb.WriteString("unknown: error\n")
	} else {
		rb, _ := json.Marshal(y.Interface())
		switch {
		case bytes.Contains(rb, []byte("zzUnknownMember")):
			sb.WriteString("unknown: kept\n")
		default:
			sb.WriteString("unknown: dropped\n")
		}
	}
	// Key case: change the case of the first key that has a letter.
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	res := "n/a"
	for _, k := range keys {
		sw := swapCase(k)
		if sw == k {
			continue
		}
		o3 := map[string]json.RawMessage{}
		for k2, v := range obj {
			if k2 != k {
				o3[k2] = v
			}
		}
		o3[sw] = obj[k]
		cb, _ := json.Marshal(o3)
		z := newValue(c)
		if err := json.Unmarshal(cb, z.Interface()); err != nil {
			res = "rejected"
		} else {
			zb, _ := json.Marshal(z.Interface())
			if bytes.Equal(zb, b) {
				res = "insensitive"
			} else {
				res = "exact"
			}
		}
		break
	}
	sb.WriteString("keycase: " + res + "\n")
	return sb.String()
}

func swapCase(s string) string {
	r := []rune(s)
	for i, c := range r {
		switch {
		case c >= 'a' && c <= 'z':
			r[i] = c - 32
			return string(r)
		case c >= 'A' && c <= 'Z':
			r[i] = c + 32
			return string(r)
		}
	}
	return s
}

func compareGolden(t *testing.T, path string, got map[string]string) {
	t.Helper()
	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString("== " + k + "\n" + got[k])
	}
	if os.Getenv("JSONRT_UPDATE") != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden %s missing: run with JSONRT_UPDATE=1 to create it and review the file: %v", path, err)
	}
	if string(want) != sb.String() {
		t.Errorf("golden %s differs (a marshaler, an unknown-member rule or key-case rule changed). If intended, rerun with JSONRT_UPDATE=1 and review the diff.\n%s", path, firstDiff(string(want), sb.String()))
	}
}

func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			return fmt.Sprintf("line %d\n want: %s\n  got: %s", i+1, trunc([]byte(al[i])), trunc([]byte(bl[i])))
		}
	}
	return fmt.Sprintf("length differs: %d vs %d lines", len(al), len(bl))
}
