// Package kindsmatrix is the shared body of the per-package kind matrices
// (work item W4): every package's kinds_matrix_test.go registers its entries
// with adversarial.Register (a literal, so registrylint can read it) and then
// has two tests:
//
//	func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }
//	func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
//	func TestCloneNoAliasing(t *testing.T)  { kindsmatrix.CheckCopies(t, clones) }
//
// Run executes each entry over every adversarial kind in a child process (a
// hang or a fatal overflow fails the one kind by name, never the package) and
// then compares the outcome of every kind of group adversarial.GroupOrdinary
// with the reference golden testdata/kinds/<entry>.golden.json when the
// references map says the entry has one. CheckCopies copies a fixture of each
// container kind and proves the copy and the original share nothing.
//
// Goldens are written, never edited by hand, by a run with
// KINDS_GOLDEN_UPDATE=1 on a checkout of the reference commit (4f4eb4625).
package kindsmatrix

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// ReferenceCommit is the commit the goldens come from.
const ReferenceCommit = "4f4eb4625"

type unhashableStruct struct{ V any }

func init() {
	adversarial.RegisterKinds(
		adversarial.Kind{Name: "km-unhashable-array", Group: "km", JSON: adversarial.VerdictOK,
			Note:  "round 108: comparable by the Go spec, panics as a map key",
			Build: func() any { return [2]any{map[string]any{"a": 1}, 1} }},
		adversarial.Kind{Name: "km-unhashable-struct", Group: "km", JSON: adversarial.VerdictOK,
			Note:  "round 108: struct holding a map in an interface field",
			Build: func() any { return unhashableStruct{V: map[string]any{"a": 1}} }},
		adversarial.Kind{Name: "km-unhashable-array-in-map", Group: "km", JSON: adversarial.VerdictOK,
			Note:  "round 108: array holding a slice below a map",
			Build: func() any { return map[string]any{"x": [1]any{[]any{1}}} }},
		adversarial.Kind{Name: "km-cyclic-enum-schema", Group: "km", Cyclic: true, JSON: adversarial.VerdictCycle,
			Note: "round 108: cyclic value inside an enum",
			Build: func() any {
				m := map[string]any{"name": "x"}
				m["self"] = m
				return map[string]any{"type": "string", "enum": []any{m}}
			}},
	)
}

// OrdinaryKind registers an extra acyclic input in group ordinary: its
// outcome is part of every entry's golden in the package (use it for a shape
// the entry's walker treats specially, such as a $ref or a credential key).
// Call it from init in the package's kinds_matrix_test.go.
func OrdinaryKind(name string, build func() any) {
	adversarial.RegisterKinds(adversarial.Kind{Name: "ord-" + name, Group: adversarial.GroupOrdinary, JSON: adversarial.VerdictOK,
		Note: "package-specific ordinary input", Build: build})
}

// goldenPath maps an entry name to a file name that survives a case-insensitive
// file system (Plain and plain are two entries): "/" becomes "+" and each
// upper-case letter becomes "~" and its lower-case letter.
func goldenPath(entry string) string {
	var b strings.Builder
	for _, r := range entry {
		switch {
		case r == '/':
			b.WriteByte('+')
		case r >= 'A' && r <= 'Z':
			b.WriteByte('~')
			b.WriteRune(r + ('a' - 'A'))
		default:
			b.WriteRune(r)
		}
	}
	return filepath.Join("testdata", "kinds", b.String()+".golden.json")
}

type golden struct {
	Reference string                         `json:"reference"`
	Entry     string                         `json:"entry"`
	Kinds     map[string]adversarial.Outcome `json:"kinds"`
}

// Run is the body of TestAdversarialKinds. references maps every registered
// entry to "4f4eb4625" (a golden exists) or "none: <why the reference has no
// such entry>"; an entry missing from the map fails with the line to add.
func Run(t *testing.T, references map[string]string) {
	t.Helper()
	update := os.Getenv("KINDS_GOLDEN_UPDATE") != ""
	names, err := entryNames(adversarial.Entries())
	if err != nil {
		t.Fatal(err)
	}
	for name := range references {
		if _, ok := adversarial.Lookup(name); !ok {
			t.Errorf("references names %q, which is not a registered entry: remove the line or register it", name)
		}
	}
	for _, name := range names {
		e, _ := adversarial.Lookup(name)
		ref, ok := references[name]
		if !ok {
			t.Errorf("entry %q has no references line: add `%q: %q,` (reference golden from the %s export) or `%q: \"none: <why>\",`", name, name, ReferenceCommit, ReferenceCommit, name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rep, err := adversarial.Run(e, adversarial.RunOptions{})
			if err != nil {
				t.Fatal(err)
			}
			adversarial.Check(t, e, rep)
			checkGolden(t, e, rep, ref, update)
		})
	}
}

// entryNames lists the entries a package's matrix runs (the selftest/ entries
// are the harness's own). No entry is an error: a matrix over nothing passes
// for nothing.
func entryNames(entries []adversarial.Entry) ([]string, error) {
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name, "selftest/") {
			continue
		}
		names = append(names, e.Name)
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no adversarial entry registered in this package")
	}
	return names, nil
}

func ordinaryOutcomes(e adversarial.Entry, rep *adversarial.Report) map[string]adversarial.Outcome {
	out := map[string]adversarial.Outcome{}
	for _, k := range e.KindsFor() {
		if k.Group != adversarial.GroupOrdinary || k.Cyclic {
			continue
		}
		if o, ok := rep.Outcomes[k.Name]; ok {
			out[k.Name] = o
		}
	}
	return out
}

func checkGolden(t *testing.T, e adversarial.Entry, rep *adversarial.Report, ref string, update bool) {
	t.Helper()
	for _, p := range goldenProblems(e, rep, ref, update) {
		t.Error(p)
	}
}

// goldenProblems compares (or, with update, writes) the golden of one entry and
// returns one message per problem.
func goldenProblems(e adversarial.Entry, rep *adversarial.Report, ref string, update bool) []string {
	var out []string
	addf := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	got := ordinaryOutcomes(e, rep)
	path := goldenPath(e.Name)
	hasRef := ref == ReferenceCommit
	if !hasRef && !strings.HasPrefix(ref, "none: ") {
		addf("%s: references value %q must be %q or \"none: <why>\"", e.Name, ref, ReferenceCommit)
		return out
	}
	if update {
		if !hasRef {
			return nil
		}
		b, err := json.MarshalIndent(golden{Reference: ReferenceCommit, Entry: e.Name, Kinds: got}, "", " ")
		if err == nil {
			err = os.MkdirAll(filepath.Dir(path), 0o755)
		}
		if err == nil {
			err = os.WriteFile(path, append(b, '\n'), 0o644)
		}
		if err != nil {
			addf("%s: writing %s: %v", e.Name, path, err)
		}
		return out
	}
	raw, err := os.ReadFile(path)
	if !hasRef {
		if err == nil {
			addf("%s: %s exists but references says %q; delete the file or fix the line", e.Name, path, ref)
		}
		return out
	}
	if err != nil {
		addf("%s: reference golden %s missing (%v); regenerate on a %s export with KINDS_GOLDEN_UPDATE=1 or mark the entry \"none: <why>\"", e.Name, path, err, ReferenceCommit)
		return out
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		addf("%s: %s: %v", e.Name, path, err)
		return out
	}
	if len(g.Kinds) == 0 || len(got) == 0 {
		addf("%s: the golden holds %d kind(s) and %d kind(s) ran: a comparison of nothing proves nothing", e.Name, len(g.Kinds), len(got))
		return out
	}
	var kinds []string
	for k := range g.Kinds {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		want := g.Kinds[k]
		have, ran := got[k]
		if !ran {
			addf("%s: golden kind %q did not run (kind removed or crashed)", e.Name, k)
			continue
		}
		if want != have {
			addf("%s: kind %q differs from the %s reference\n  reference: %+v\n  now:       %+v\n  (an intended behavior change needs a Spec-Change trailer and a regenerated golden)", e.Name, k, g.Reference, want, have)
		}
	}
	var extra []string
	for k := range got {
		if _, ok := g.Kinds[k]; !ok {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		addf("%s: ordinary kind %q has no golden outcome; regenerate the golden on the %s export", e.Name, k, ReferenceCommit)
	}
	return out
}

// ErrorOnCycle returns an Entry.Check that requires a non-nil error (carrying
// contains, when set) for every cyclic kind except those of the leaf groups.
// Use it instead of OnCycle: CycleError when the entry hands a json.Marshaler
// to encoding/json as a leaf (cycleguard.Check does the same), so the cycle
// behind a marshaler is not the entry's to find.
func ErrorOnCycle(contains string, leafGroups ...string) func(adversarial.Kind, adversarial.Outcome) error {
	return func(k adversarial.Kind, o adversarial.Outcome) error {
		if !k.Cyclic {
			return nil
		}
		for _, g := range leafGroups {
			if k.Group == g {
				return nil
			}
		}
		if o.Err == "" {
			return fmt.Errorf("accepted cyclic kind %q (group %s) without an error; result %q", k.Name, k.Group, o.Out)
		}
		if contains != "" && !strings.Contains(o.Err, contains) {
			return fmt.Errorf("error for cyclic kind %q does not contain %q: %s", k.Name, contains, o.Err)
		}
		return nil
	}
}

// AcyclicKinds lists the names of the light kinds that are not cyclic, for an
// entry that only ever sees a decoded JSON value (a cycle cannot exist
// there). Call it in the init function after every RegisterKinds call.
func AcyclicKinds() []string {
	var out []string
	for _, k := range adversarial.AllKinds() {
		if !k.Cyclic && !k.Heavy {
			out = append(out, k.Name)
		}
	}
	return out
}

// Encode is the front half of an entry that takes bytes: it encodes v as
// encoding/json does and returns the error for a value that cannot be encoded
// (every cyclic kind), so the entry reports it instead of walking it.
//
// A value that reaches itself through pointers alone is that error on every
// Go release: encoding/json reports it up to Go 1.26, and Go 1.27's encoder
// would not stop on it (cycleguard.CheckEncode).
func Encode(v any) ([]byte, error) {
	if err := cycleguard.FindJSONLoop(v); err != nil && !errors.Is(err, cycleguard.ErrTooDeep) {
		return nil, err
	}
	return json.Marshal(v)
}

// Decoded encodes v and decodes it again into the generic shape a parser
// would hand a walker (map[string]any, []any, float64, string, bool, nil).
func Decoded(v any) (any, error) {
	b, err := Encode(v)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// KindsWithout lists every light kind except the named ones (for an entry
// whose cost on a 10,000-deep chain is the cost of its encoder, not of the
// guard; say why at the call site). A name that is not a kind panics, so a
// renamed kind cannot silently re-enter the list.
func KindsWithout(names ...string) []string {
	skip := map[string]bool{}
	for _, n := range names {
		if _, ok := adversarial.KindByName(n); !ok {
			panic("kindsmatrix.KindsWithout: unknown kind " + n)
		}
		skip[n] = true
	}
	var out []string
	for _, k := range adversarial.AllKinds() {
		if !k.Heavy && !skip[k.Name] {
			out = append(out, k.Name)
		}
	}
	return out
}

// ErrorOnCycleIn is ErrorOnCycle for an entry that reads only the containers
// of the listed groups (a walker over JSON-shaped values does not walk a
// pointer or a struct): a cyclic kind of another group is not required to
// fail, only to terminate.
func ErrorOnCycleIn(contains string, groups ...string) func(adversarial.Kind, adversarial.Outcome) error {
	return func(k adversarial.Kind, o adversarial.Outcome) error {
		if !k.Cyclic {
			return nil
		}
		for _, g := range groups {
			if k.Group == g {
				return ErrorOnCycle(contains)(k, o)
			}
		}
		return nil
	}
}

// SchemaKinds are the names of the schema-wrapper kinds of schemakinds, for
// an entry that takes a schema in any form.
func SchemaKinds() []string {
	var out []string
	for _, k := range adversarial.AllKinds() {
		if k.Group == adversarial.GroupSchema {
			out = append(out, k.Name)
		}
	}
	return out
}
