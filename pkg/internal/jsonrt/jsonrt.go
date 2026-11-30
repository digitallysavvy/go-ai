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
	"time"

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
	// NotSerialized maps a top-level Go field to the reason Marshal does not
	// write it (json:"-", a documented omission, state rebuilt on decode). Every
	// other field must show up in the marshaled bytes: reflectfill-style unique
	// markers are put on every string / number leaf and each must be found in
	// the output, so a marshaler that drops or renames a field fails. A listed
	// field whose marker does appear fails too (stale entry). Its Go value is
	// also exempt from the equality check below.
	NotSerialized map[string]string
	// Normalised maps a top-level Go field to the documented reason the decoded
	// value is not reflect.DeepEqual to the original even though the JSON is
	// stable (nil vs empty slice, two Go fields feeding one member, state
	// derived on decode). Any other difference fails; a listed field that never
	// differs fails (stale entry).
	Normalised map[string]string
	// Discriminators maps a string field name (at any depth) that selects the
	// serialized shape (Type, Mode, Action ...) to the values that pick each
	// shape. The marker run is repeated once per index, setting every such field
	// to values[i%len]; the field itself is not marked. A field counts as
	// serialized when all its markers appear in at least one run.
	Discriminators map[string][]string
	// Alternatives maps a top-level Go field that holds alternate
	// representations of one value (a union such as Text / Message, where one
	// wins) to the reason; at least one of its markers must appear, and the
	// equality check is skipped for it like for NotSerialized.
	Alternatives map[string]string
	// Open, when set, names a type whose marker / equality checks are not yet
	// resolved (reason and defect candidate in cr-th-L.md). The round trip,
	// determinism and golden still run; the two field-level checks do not.
	Open string
}

// Run runs every case as a subtest and checks that the cases and the rows of
// marshalers.tsv that name this test (pkgDir:TestJSONRoundTripAllTypes) agree.
func Run(t *testing.T, pkgDir string, cases []Case) {
	t.Helper()
	if err := requireCases(cases); err != nil {
		t.Fatal(err)
	}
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

// requireCases: a round trip over no case passes for nothing.
func requireCases(cases []Case) error {
	if len(cases) == 0 {
		return fmt.Errorf("jsonrt: no round-trip case registered in this package: the table of cases is empty")
	}
	return nil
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
	if len(c.Discriminators) > 0 {
		p := reflect.New(c.Type)
		p.Elem().Set(v)
		setDisc(p.Elem(), c.Discriminators)
		v = p.Elem()
	}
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
	diffSeen := map[string]bool{}
	examples := map[string]string{}
	var known []string
	seen := map[string]bool{}
	variant := func(what string, x reflect.Value, b []byte) {
		if c.Skip != "" || c.OneWay != "" {
			return
		}
		if id, isKnown := c.Known[what]; isKnown {
			seen[what] = true
			if !probe(c, x, b) {
				known = append(known, what+" ("+id+")")
				return
			}
			t.Errorf("%s [%s]: listed as known defect %s but it round-trips now: remove it from Known %s", c.Type, what, id, repro)
			return
		}
		for _, f := range roundTrip(t, c, what, x, b, repro, examples) {
			diffSeen[f] = true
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
	var norm []string
	for f := range diffSeen {
		norm = append(norm, f)
	}
	sort.Strings(norm)
	var unmarked []string
	if c.Open == "" {
		checkEquality(t, c, norm, examples, repro)
		unmarked = checkMarkers(t, c, repro)
	}
	skip := ""
	if len(known) > 0 {
		sort.Strings(known)
		skip = "known defect, see cr-th-L.md: " + strings.Join(known, "; ")
	}
	if c.Skip != "" {
		skip = "known defect, see cr-th-L.md: " + c.Skip
	}
	return describe(c, xp, b1, norm, unmarked), skip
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
// decoded value gives b again. It returns the top-level Go fields whose decoded
// value is not reflect.DeepEqual to the original (checked by checkEquality
// against the case's Normalised / NotSerialized lists).
func roundTrip(t *testing.T, c Case, what string, x reflect.Value, b []byte, repro string, ex map[string]string) []string {
	t.Helper()
	if t.Failed() { // one failure per case is enough to name the defect
		return nil
	}
	y := newValue(c)
	if err := json.Unmarshal(b, y.Interface()); err != nil {
		t.Errorf("%s [%s]: Unmarshal(Marshal(x)) failed: %v\njson: %s\n%s", c.Type, what, err, trunc(b), repro)
		return nil
	}
	b2, err := json.Marshal(y.Interface())
	if err != nil || !sameJSON(b, b2) {
		i := 0
		for i < len(b) && i < len(b2) && b[i] == b2[i] {
			i++
		}
		lo := max(0, i-60)
		t.Errorf("%s [%s]: Marshal(Unmarshal(Marshal(x))) != Marshal(x), data lost or altered (err=%v)\nfirst difference at byte %d\nwant json: ...%s\n got json: ...%s\n%s", c.Type, what, err, i, trunc(b[lo:min(len(b), i+200)]), trunc(b2[lo:min(len(b2), i+200)]), repro)
		return nil
	}
	d := fieldDiffs(c.Type, x, y)
	for _, f := range d {
		if _, ok := ex[f]; !ok {
			xv, yv := any("(state)"), any("(state)")
			if c.Type.Kind() == reflect.Struct && f != "(unexported state)" {
				if fi, ok := fieldByName(c.Type, f); ok {
					xv, yv = x.Elem().FieldByIndex(fi).Interface(), y.Elem().FieldByIndex(fi).Interface()
				}
			}
			ex[f] = fmt.Sprintf("%s: %.70v -> %.70v", what, fmt.Sprintf("%#v", xv), fmt.Sprintf("%#v", yv))
		}
	}
	return d
}

func fieldByName(typ reflect.Type, name string) ([]int, bool) {
	for _, f := range reflectfill.Fields(typ) {
		if f.Path == name {
			return f.Index, true
		}
	}
	return nil, false
}

// rootField names the whole value for types that are not structs.
const rootField = "(value)"

// fieldDiffs lists the top-level Go fields where x and y differ.
func fieldDiffs(typ reflect.Type, x, y reflect.Value) []string {
	xe, ye := x.Elem(), y.Elem()
	if reflect.DeepEqual(xe.Interface(), ye.Interface()) {
		return nil
	}
	if typ.Kind() != reflect.Struct {
		return []string{rootField}
	}
	var out []string
	for _, f := range reflectfill.Fields(typ) {
		if !reflect.DeepEqual(xe.FieldByIndex(f.Index).Interface(), ye.FieldByIndex(f.Index).Interface()) {
			out = append(out, f.Path)
		}
	}
	if len(out) == 0 {
		out = []string{"(unexported state)"}
	}
	return out
}

// checkEquality fails for a difference that is not documented and for a
// documented one that never happens.
func checkEquality(t *testing.T, c Case, differed []string, examples map[string]string, repro string) {
	t.Helper()
	if c.Skip != "" || c.OneWay != "" || len(c.Known) > 0 {
		return
	}
	var undocumented []string
	for _, f := range differed {
		_, n := c.Normalised[f]
		_, s := c.NotSerialized[f]
		_, al := c.Alternatives[f]
		if !n && !s && !al {
			undocumented = append(undocumented, fmt.Sprintf("%q: \"<reason>\" /* %s */", f, examples[f]))
		}
	}
	if len(undocumented) > 0 {
		t.Errorf("%s: reflect.DeepEqual(x, Unmarshal(Marshal(x))) fails for fields not in the case's Normalised list. If the JSON is right and the Go value legitimately normalises, add to the Case: Normalised: map[string]string{%s}; otherwise this is a defect (data lost on the way back) %s", c.Type, strings.Join(undocumented, ", "), repro)
	}
	for f := range c.Normalised {
		if !slices.Contains(differed, f) {
			t.Errorf("%s: Normalised lists %q but it round-trips equal now: remove the entry %s", c.Type, f, repro)
		}
	}
}

func trunc(b []byte) string {
	if len(b) > 600 {
		return string(b[:600]) + "..."
	}
	return string(b)
}

// describe builds the golden entry: marshaled bytes, unknown-member behavior
// and key-case behavior.
func describe(c Case, x reflect.Value, b []byte, norm []string, unmarked []string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "json: %s\n", b)
	switch {
	case c.Skip != "":
		sb.WriteString("goequal: skipped (known defect)\n")
	case c.OneWay != "":
		sb.WriteString("goequal: one-way (" + c.OneWay + ")\n")
	case len(norm) == 0:
		sb.WriteString("goequal: yes\n")
	default:
		sb.WriteString("goequal: normalised fields " + strings.Join(norm, ",") + "\n")
	}
	if len(unmarked) > 0 {
		sb.WriteString("unmarked: " + strings.Join(unmarked, ",") + "\n")
	}
	for i, in := range c.WireIn {
		w := newValue(c)
		if err := json.Unmarshal([]byte(in), w.Interface()); err != nil {
			fmt.Fprintf(&sb, "wire[%d]: %s => error: %v\n", i, in, err)
			continue
		}
		out, err := json.Marshal(w.Interface())
		fmt.Fprintf(&sb, "wire[%d]: %s => %s (err=%v)\n", i, in, out, err)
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

// goldenT is the part of *testing.T compareGolden uses (the self-tests pass a recorder).
type goldenT interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
	Errorf(format string, args ...any)
}

func compareGolden(t goldenT, path string, got map[string]string) {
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
	if len(want) == 0 || len(got) == 0 {
		t.Fatalf("golden %s holds %d byte(s) for %d case(s): a comparison of nothing proves nothing", path, len(want), len(got))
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

// checkMarkers puts a distinct marker on every string and number leaf of a
// filled value, marshals it and requires every marker in the output, except
// for fields in NotSerialized. It returns the fields that carry no marker at
// all (only bools, bytes, times, nils): those are not checked.
func checkMarkers(t *testing.T, c Case, repro string) []string {
	t.Helper()
	runs := 1
	for _, v := range c.Discriminators {
		runs = max(runs, len(v))
	}
	var names []string
	if c.Type.Kind() == reflect.Struct {
		for _, f := range reflectfill.Fields(c.Type) {
			names = append(names, f.Path)
		}
	} else {
		names = []string{rootField}
	}
	for f := range c.NotSerialized {
		if !slices.Contains(names, f) {
			t.Errorf("%s: NotSerialized lists %q which is not a field of the type %s", c.Type, f, repro)
		}
	}
	foundAt := map[string]bool{}      // marker seen in some run
	allMarks := map[string][]string{} // field -> its markers (run 0; markers repeat per run)
	anyMarkers := map[string]bool{}   // field has markers
	var lastOut []byte
	for run := 0; run < runs; run++ {
		xp := reflect.New(c.Type)
		if c.Make != nil {
			xp.Elem().Set(reflect.ValueOf(c.Make()).Elem())
		} else {
			xp.Elem().Set(fill(c, 2))
		}
		m := &marker{byField: map[string][]string{}, disc: c.Discriminators, run: run}
		if c.Type.Kind() == reflect.Struct {
			for _, f := range reflectfill.Fields(c.Type) {
				m.field = f.Path
				m.walkField(xp.Elem().FieldByIndex(f.Index), f.Path)
			}
		} else {
			m.field = rootField
			m.walkField(xp.Elem(), "")
		}
		b, err := json.Marshal(xp.Interface())
		if err != nil {
			t.Errorf("%s: Marshal of the marker-filled value failed: %v (set Discriminators or a Make so the marker value is valid) %s", c.Type, err, repro)
			return nil
		}
		lastOut = b
		out := string(b)
		for _, f := range names {
			ms := m.byField[f]
			if len(ms) == 0 {
				continue
			}
			anyMarkers[f] = true
			allMarks[f] = append(allMarks[f], ms...)
			for _, mk := range ms {
				if strings.Contains(out, mk) {
					foundAt[mk] = true
				}
			}
		}
	}
	var missing, unmarked []string
	for _, f := range names {
		if !anyMarkers[f] {
			unmarked = append(unmarked, f)
			continue
		}
		_, exempt := c.NotSerialized[f]
		_, alt := c.Alternatives[f]
		found, lost := 0, 0
		for _, mk := range allMarks[f] {
			if foundAt[mk] {
				found++
			} else {
				lost++
			}
		}
		switch {
		case exempt && found > 0:
			t.Errorf("%s: NotSerialized lists %q but %d of its markers appear in the output: remove the entry %s", c.Type, f, found, repro)
		case alt && found == 0:
			missing = append(missing, fmt.Sprintf("%q: \"<reason>\" (an Alternatives field needs one marker in the output)", f))
		case alt && lost == 0:
			t.Errorf("%s: Alternatives lists %q but all its markers appear now: remove the entry %s", c.Type, f, repro)
		case !exempt && !alt && lost > 0:
			missing = append(missing, fmt.Sprintf("%q: \"<reason>\"", f))
		}
	}
	if len(missing) > 0 {
		t.Errorf("%s: Marshal drops or renames data: the markers of these fields are not in the output: %s. If the omission is intended add to the Case: NotSerialized: map[string]string{%s}; if the shape depends on a Type / Mode field add Discriminators; otherwise this is a defect %s\noutput: %s", c.Type, strings.Join(missing, ", "), strings.Join(missing, ", "), repro, trunc(lastOut))
	}
	return unmarked
}

type marker struct {
	n       int
	field   string
	byField map[string][]string
	disc    map[string][]string
	run     int
}

// walkField is walk for a struct field named name: a discriminator is set to
// its value for this run instead of a marker.
func (m *marker) walkField(v reflect.Value, name string) {
	if vals, ok := m.disc[name]; ok && v.Kind() == reflect.String && v.CanSet() {
		v.SetString(vals[m.run%len(vals)])
		return
	}
	m.walk(v)
}

func (m *marker) next() int { m.n++; return m.n }

func (m *marker) add(s string) { m.byField[m.field] = append(m.byField[m.field], s) }

// walk replaces every string / integer / float leaf under v by a unique marker.
func (m *marker) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			s := fmt.Sprintf("mk%d_%s", m.next(), m.field)
			v.SetString(s)
			m.add(s)
		}
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint32, reflect.Uint64:
		if v.CanSet() {
			n := 9000000 + m.next()
			if v.CanInt() {
				v.SetInt(int64(n))
			} else {
				v.SetUint(uint64(n))
			}
			m.add(fmt.Sprint(n))
		}
	case reflect.Float32, reflect.Float64:
		if v.CanSet() {
			n := 5000000 + m.next()
			v.SetFloat(float64(n) + 0.25)
			m.add(fmt.Sprintf("%d.25", n))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			m.walk(v.Elem())
		}
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		e := reflect.New(v.Elem().Type()).Elem()
		e.Set(v.Elem())
		m.walk(e)
		v.Set(e)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() || v.Type() == reflect.TypeFor[json.Number]() {
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				m.walkField(v.Field(i), v.Type().Field(i).Name)
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		for i := 0; i < v.Len(); i++ {
			m.walk(v.Index(i))
		}
	case reflect.Map:
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i].Interface()) < fmt.Sprint(keys[j].Interface()) })
		for _, k := range keys {
			e := reflect.New(v.Type().Elem()).Elem()
			e.Set(v.MapIndex(k))
			m.walk(e)
			v.SetMapIndex(k, e)
		}
	}
}

// setDisc sets every string field named as a discriminator, at any depth, to
// its first value (the round trip uses the first shape; the marker runs use all).
func setDisc(v reflect.Value, disc map[string][]string) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() && v.Kind() == reflect.Pointer {
			setDisc(v.Elem(), disc)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			sf := v.Type().Field(i)
			if !sf.IsExported() {
				continue
			}
			if vals, ok := disc[sf.Name]; ok && v.Field(i).Kind() == reflect.String {
				v.Field(i).SetString(vals[0])
				continue
			}
			setDisc(v.Field(i), disc)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			setDisc(v.Index(i), disc)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			e := reflect.New(v.Type().Elem()).Elem()
			e.Set(v.MapIndex(k))
			setDisc(e, disc)
			v.SetMapIndex(k, e)
		}
	}
}
