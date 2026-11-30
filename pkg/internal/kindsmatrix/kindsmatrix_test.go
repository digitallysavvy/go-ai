package kindsmatrix

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

func deepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = deepCopy(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepCopy(e)
		}
		return out
	}
	return v
}

func fixtures() map[string]any {
	return map[string]any{
		"nested": map[string]any{"a": map[string]any{"b": []any{"c"}}, "s": []any{"x", map[string]any{"k": 1}}},
		"flat":   map[string]any{"a": "b", "c": 1.5},
		"slice":  []any{[]any{"a"}, "b"},
	}
}

func TestCloneCheckPassesADeepCopy(t *testing.T) {
	c := Clone{Row: "test.deep", Fixtures: fixtures, Copy: deepCopy}
	if p := c.Problems(); len(p) > 0 {
		t.Fatalf("a deep copy reported problems: %v", p)
	}
}

func TestCloneCheckCatchesSharing(t *testing.T) {
	shallow := func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, e := range x {
				out[k] = e
			}
			return out
		case []any:
			return append([]any(nil), x...)
		}
		return v
	}
	c := Clone{Row: "test.shallow", Fixtures: fixtures, Copy: shallow}
	p := strings.Join(c.Problems(), "\n")
	for _, want := range []string{"shares", "mutating the copy changed the original", "mutating the original changed the copy"} {
		if !strings.Contains(p, want) {
			t.Errorf("a one-level copy at depth 0 did not report %q:\n%s", want, p)
		}
	}
	// the same copy is correct for what it says it copies: one level
	if p := (Clone{Row: "test.shallow1", Fixtures: func() map[string]any { return map[string]any{"flat": fixtures()["flat"], "slice": []any{"a", "b"}} }, Copy: shallow, Depth: 1}).Problems(); len(p) > 0 {
		t.Errorf("one-level copy at Depth 1 reported %v", p)
	}
	// returning the source itself
	same := Clone{Row: "test.same", Fixtures: fixtures, Copy: func(v any) any { return v }}
	if len(same.Problems()) == 0 {
		t.Error("returning the source was not caught")
	}
	// a copy that drops a key
	drop := Clone{Row: "test.drop", Fixtures: fixtures, Copy: func(v any) any {
		if m, ok := deepCopy(v).(map[string]any); ok {
			for k := range m {
				delete(m, k)
				break
			}
			return m
		}
		return deepCopy(v)
	}}
	if len(drop.Problems()) == 0 {
		t.Error("a copy that differs from the source was not caught")
	}
}

func TestAnyFixturesAreIndependentAndEqual(t *testing.T) {
	a, b := AnyFixtures(), AnyFixtures()
	if len(a) == 0 || !reflect.DeepEqual(a, b) {
		t.Fatal("AnyFixtures must return equal values on every call")
	}
	mutate(a["map-nested"], 0)
	if reflect.DeepEqual(a, b) {
		t.Fatal("mutate changed nothing")
	}
	if !reflect.DeepEqual(AnyFixtures(), b) {
		t.Fatal("AnyFixtures returned shared state")
	}
}

func TestGoldenPathSurvivesCaseInsensitiveFileSystems(t *testing.T) {
	if goldenPath("x.Plain") == goldenPath("x.plain") || strings.EqualFold(goldenPath("x.Plain"), goldenPath("x.plain")) {
		t.Fatal("entries that differ only in case need different file names")
	}
}

func TestErrorOnCycle(t *testing.T) {
	cyc := adversarial.Kind{Name: "c", Group: "map", Cyclic: true}
	if err := ErrorOnCycle("")(cyc, adversarial.Outcome{}); err == nil {
		t.Error("a cyclic kind without an error passed")
	}
	if err := ErrorOnCycle("")(cyc, adversarial.Outcome{Err: "x"}); err != nil {
		t.Error(err)
	}
	if err := ErrorOnCycle("", "map")(cyc, adversarial.Outcome{}); err != nil {
		t.Error("a leaf group must be exempt")
	}
	if err := ErrorOnCycleIn("", "slice")(cyc, adversarial.Outcome{}); err != nil {
		t.Error("a group the entry does not read must be exempt")
	}
}

func TestGoldenDetectsAChangedOutcome(t *testing.T) {
	t.Chdir(t.TempDir())
	e := adversarial.Entry{Name: "x.F", Kinds: []string{"ordinary-object"}}
	rep := func(out string) *adversarial.Report {
		return &adversarial.Report{Outcomes: map[string]adversarial.Outcome{"ordinary-object": {Out: out}}}
	}
	if p := goldenProblems(e, rep("1"), ReferenceCommit, true); len(p) != 0 {
		t.Fatalf("writing the golden: %v", p)
	}
	if p := goldenProblems(e, rep("1"), ReferenceCommit, false); len(p) != 0 {
		t.Fatalf("an unchanged outcome reported %v", p)
	}
	if p := goldenProblems(e, rep("2"), ReferenceCommit, false); len(p) != 1 || !strings.Contains(p[0], "differs") {
		t.Fatalf("a changed outcome was not reported: %v", p)
	}
	if p := goldenProblems(e, &adversarial.Report{Outcomes: map[string]adversarial.Outcome{}}, ReferenceCommit, false); len(p) != 1 {
		t.Fatalf("a kind that did not run was not reported: %v", p)
	}
	if p := goldenProblems(e, rep("1"), "none: new", false); len(p) != 1 || !strings.Contains(p[0], "exists but") {
		t.Fatalf("a stale golden was not reported: %v", p)
	}
	other := adversarial.Entry{Name: "x.G", Kinds: []string{"ordinary-object"}}
	if p := goldenProblems(other, rep("1"), ReferenceCommit, false); len(p) != 1 || !strings.Contains(p[0], "missing") {
		t.Fatalf("a missing golden was not reported: %v", p)
	}
	if p := goldenProblems(other, rep("1"), "4f4eb4625x", false); len(p) != 1 {
		t.Fatalf("a bad references value was not reported: %v", p)
	}
}

// Vacuity (R111): no entry, an empty golden and a run with no outcome fail.
func TestVacuityMatrixOfNothingFails(t *testing.T) {
	if _, err := entryNames(nil); err == nil {
		t.Fatal("a package with no entry passed")
	}
	if _, err := entryNames([]adversarial.Entry{{Name: "selftest/only"}}); err == nil {
		t.Fatal("a package with only selftest entries passed")
	}
	if names, err := entryNames([]adversarial.Entry{{Name: "selftest/a"}, {Name: "p.F"}}); err != nil || len(names) != 1 {
		t.Fatalf("names %v, err %v", names, err)
	}
	t.Chdir(t.TempDir())
	e := adversarial.Entry{Name: "x.F", Kinds: []string{"ordinary-object"}}
	path := goldenPath(e.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"reference":"`+ReferenceCommit+`","entry":"x.F","kinds":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := &adversarial.Report{Outcomes: map[string]adversarial.Outcome{"ordinary-object": {Out: "1"}}}
	if p := goldenProblems(e, rep, ReferenceCommit, false); len(p) == 0 {
		t.Fatal("an empty golden passed")
	}
	if p := goldenProblems(e, &adversarial.Report{Outcomes: map[string]adversarial.Outcome{}}, ReferenceCommit, false); len(p) == 0 {
		t.Fatal("a run with no outcome passed")
	}
}
