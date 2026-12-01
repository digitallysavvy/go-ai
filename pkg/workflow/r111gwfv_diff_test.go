package workflow

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// r111gwfvEncodeIssue matches the one issue of an input encoding/json cannot
// encode: the view reports the first such value in map iteration order, so
// which of two bad properties it names changes from run to run in both
// walkers (the view is not part of this change); the paths are masked.
var r111gwfvEncodeIssue = regexp.MustCompile(`^data(/[^ ]*)? must be JSON-encodable`)

func r111gwfvJoin(issues []string) string {
	if len(issues) == 1 {
		issues = []string{r111gwfvEncodeIssue.ReplaceAllString(issues[0], "data must be JSON-encodable")}
	}
	return strings.Join(issues, "\x00")
}

// r111gwfvBoth walks (v, sch) with the reference walker (the code of
// 66b0a9950, r111gwfv_ref_test.go) and the current one, with and without the
// memo, and returns the first difference in verdict or full issue text.
func r111gwfvBoth(v interface{}, sch map[string]interface{}) (diff string, issues int) {
	for _, memoOff := range []bool{false, true} {
		for _, capped := range []bool{true, false} {
			if !capped {
				r111grefAjvIssueBytesOverride.Store(math.MaxInt64)
				ajvIssueBytesOverride.Store(math.MaxInt64)
			}
			want := r111grefAjvCollect(v, sch, nil, "data", r111grefAjvOptions{memoOff: memoOff})
			got := ajvCollect(v, sch, nil, "data", ajvOptions{memoOff: memoOff})
			if !capped {
				r111grefAjvIssueBytesOverride.Store(0)
				ajvIssueBytesOverride.Store(0)
			}
			if len(want) != len(got) || r111gwfvJoin(want) != r111gwfvJoin(got) {
				return fmt.Sprintf("memoOff=%v capped=%v: %d issues, reference %d; first got %.200q, reference %.200q", memoOff, capped, len(got), len(want), strings.Join(got, "|"), strings.Join(want, "|")), len(got)
			}
			issues = len(got)
		}
	}
	return "", issues
}

// TestR111gwfvDifferentialMatrix: every case of the v0.5.2 matrix (kinds x
// schema shapes, the cases TestR110wfvMatrixAgainstV052 runs) gives the same
// issues, in the same order, from the reference walker and the current one.
func TestR111gwfvDifferentialMatrix(t *testing.T) {
	n, invalid := 0, 0
	for _, c := range r110wfvCases() {
		if c.kind.heavy || (r110wfvRace && r110wfvRaceDeferredKinds[c.kind.name]) {
			continue
		}
		v, sch := c.shape.place(c.kind.build()), c.shape.schema()
		diff, issues := r111gwfvBoth(v, sch)
		if diff != "" {
			t.Errorf("%s: %s", c.name(), diff)
		}
		n++
		if issues > 0 {
			invalid++
		}
	}
	if n < 2000 || invalid < 500 {
		t.Fatalf("differential matrix ran %d cases (%d with issues): too few to mean anything", n, invalid)
	}
	t.Logf("r111gwfv differential matrix: %d cases (%d with issues), each 4 ways", n, invalid)
}

// r111gwfvGen builds seeded random schemas and data. The schemas mix every
// keyword that collects issues from alternatives (anyOf, oneOf, contains,
// if/then/else, propertyNames) with "$ref" to shared definitions, so that a
// memo entry is stored inside a failing alternative and replayed after the
// alternative was dropped. The data shares containers (a DAG).
type r111gwfvGen struct {
	r    *rand.Rand
	pool []interface{}
}

func (g *r111gwfvGen) ref() map[string]interface{} {
	return map[string]interface{}{"$ref": fmt.Sprintf("#/$defs/d%d", g.r.Intn(3))}
}

func (g *r111gwfvGen) list(depth int, lo int) []interface{} {
	out := make([]interface{}, lo+g.r.Intn(3))
	for i := range out {
		out[i] = g.schema(depth - 1)
	}
	return out
}

func (g *r111gwfvGen) schema(depth int) map[string]interface{} {
	if depth <= 0 {
		switch g.r.Intn(6) {
		case 0:
			return g.ref()
		case 1:
			return map[string]interface{}{}
		}
		types := []string{"string", "number", "integer", "boolean", "null", "object", "array"}
		return map[string]interface{}{"type": types[g.r.Intn(len(types))]}
	}
	switch g.r.Intn(13) {
	case 0:
		return map[string]interface{}{"anyOf": g.list(depth, 1)}
	case 1:
		return map[string]interface{}{"oneOf": g.list(depth, 1)}
	case 2:
		return map[string]interface{}{"allOf": g.list(depth, 1)}
	case 3:
		return map[string]interface{}{"not": g.schema(depth - 1)}
	case 4:
		return map[string]interface{}{"if": g.schema(depth - 1), "then": g.schema(depth - 1), "else": g.schema(depth - 1)}
	case 5:
		return map[string]interface{}{"type": "array", "items": g.schema(depth - 1), "minItems": float64(g.r.Intn(3))}
	case 6:
		s := map[string]interface{}{"contains": g.schema(depth - 1)}
		if g.r.Intn(2) == 0 {
			s["minContains"] = float64(g.r.Intn(3))
			s["maxContains"] = float64(1 + g.r.Intn(3))
			s["$schema"] = "https://json-schema.org/draft/2020-12/schema"
		}
		return s
	case 7:
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": g.schema(depth - 1), "b": g.schema(depth - 1)}, "required": []interface{}{"a"}}
	case 8:
		s := map[string]interface{}{"propertyNames": g.schema(depth - 1), "additionalProperties": g.schema(depth - 1)}
		if g.r.Intn(2) == 0 {
			s["propertyNames"] = map[string]interface{}{"maxLength": 1.0}
		}
		return s
	case 9:
		// The motif that stores a memo entry in a dropped alternative and
		// replays it after: the same definition in an anyOf that holds on its
		// second branch and again beside it.
		d := g.ref()
		return map[string]interface{}{"allOf": []interface{}{
			map[string]interface{}{"anyOf": []interface{}{d, g.schema(depth - 1)}},
			d, d,
		}}
	case 10:
		d := g.ref()
		return map[string]interface{}{"allOf": []interface{}{
			map[string]interface{}{"oneOf": []interface{}{d, g.schema(depth - 1), g.schema(depth - 1)}},
			d,
			map[string]interface{}{"contains": d},
		}}
	case 11:
		return g.ref()
	}
	return map[string]interface{}{"enum": []interface{}{1.0, "a", nil}, "type": []interface{}{"string", "number"}}
}

func (g *r111gwfvGen) root() map[string]interface{} {
	defs := map[string]interface{}{}
	for i := 0; i < 3; i++ {
		defs[fmt.Sprintf("d%d", i)] = g.schema(3)
	}
	s := g.schema(3)
	s["$defs"] = defs
	return s
}

func (g *r111gwfvGen) value(depth int) interface{} {
	if len(g.pool) > 0 && g.r.Intn(4) == 0 {
		return g.pool[g.r.Intn(len(g.pool))] // a shared container
	}
	k := g.r.Intn(8)
	if depth <= 0 {
		k = g.r.Intn(4)
	}
	switch k {
	case 0:
		return float64(g.r.Intn(5))
	case 1:
		return []string{"", "a", "ab", "xyz"}[g.r.Intn(4)]
	case 2:
		return g.r.Intn(2) == 0
	case 3:
		return nil
	case 4, 5:
		a := make([]interface{}, g.r.Intn(4))
		for i := range a {
			a[i] = g.value(depth - 1)
		}
		g.pool = append(g.pool, a)
		return a
	}
	m := map[string]interface{}{}
	for _, key := range []string{"a", "b", "c", "dd"} {
		if g.r.Intn(2) == 0 {
			m[key] = g.value(depth - 1)
		}
	}
	g.pool = append(g.pool, m)
	return m
}

// TestR111gwfvDifferentialRandom: seeded random schemas x seeded random
// shared-container data, 6000 cases, reference against current.
func TestR111gwfvDifferentialRandom(t *testing.T) {
	const cases = 6000
	invalid, valid := 0, 0
	for i := 0; i < cases; i++ {
		g := &r111gwfvGen{r: rand.New(rand.NewSource(int64(i)))}
		sch := g.root()
		v := g.value(4)
		diff, issues := r111gwfvBoth(v, sch)
		if diff != "" {
			t.Errorf("seed %d: %s", i, diff)
		}
		if issues > 0 {
			invalid++
		} else {
			valid++
		}
	}
	if invalid < 1000 || valid < 500 {
		t.Fatalf("random differential: %d invalid, %d valid cases: the generator lost its balance", invalid, valid)
	}
	t.Logf("r111gwfv differential random: %d cases (%d invalid, %d valid), each 4 ways", cases, invalid, valid)
}

// TestR111gwfvMemoRevisitedAfterTruncation: a memo entry is stored inside an
// anyOf / oneOf / contains alternative that fails, the block then holds and
// drops the alternative's issues, and the same (definition, container, path)
// is applied again, and again: each replay must give the issues the walk
// gave the first time (with a cut that did not limit the capacity, the next
// append overwrote the entry). Reference against current, and the text of the
// replays is pinned.
func TestR111gwfvMemoRevisitedAfterTruncation(t *testing.T) {
	mk := func(s string) map[string]interface{} { return r110wfvJS(s)() }
	defs := `"$defs":{"d":{"type":"object","properties":{"p":{"type":"string"},"q":{"type":"number"},"r":{"type":"boolean"}},"required":["p","q","r"]}}`
	schemas := map[string]string{
		"anyOf":    `{` + defs + `,"allOf":[{"anyOf":[{"$ref":"#/$defs/d"},{}]},{"$ref":"#/$defs/d"},{"$ref":"#/$defs/d"}]}`,
		"oneOf":    `{` + defs + `,"allOf":[{"oneOf":[{"$ref":"#/$defs/d"},{}]},{"$ref":"#/$defs/d"},{"$ref":"#/$defs/d"}]}`,
		"contains": `{` + defs + `,"type":"array","allOf":[{"contains":{"$ref":"#/$defs/d"}},{"items":{"$ref":"#/$defs/d"}}]}`,
		"nested":   `{` + defs + `,"allOf":[{"anyOf":[{"allOf":[{"$ref":"#/$defs/d"},{"anyOf":[{"$ref":"#/$defs/d"},{}]}]},{}]},{"$ref":"#/$defs/d"},{"$ref":"#/$defs/d"}]}`,
		// A failing sibling before the block (so the cut keeps one issue) and
		// another after it (so the next append lands on the cut region): the
		// replay then reads the entry's own region.
		"shifted-anyOf": `{` + defs + `,"allOf":[{"type":"string"},{"anyOf":[{"$ref":"#/$defs/d"},{}]},{"type":"array"},{"$ref":"#/$defs/d"},{"$ref":"#/$defs/d"}]}`,
		"shifted-oneOf": `{` + defs + `,"allOf":[{"type":"string"},{"oneOf":[{"$ref":"#/$defs/d"},{}]},{"type":"array"},{"$ref":"#/$defs/d"},{"$ref":"#/$defs/d"}]}`,
		// The entry is stored by a condition (its issues discarded), then
		// replayed as the whole of out inside the block that drops it.
		"alias": `{` + defs + `,"allOf":[{"if":{"$ref":"#/$defs/d"},"then":{}},{"anyOf":[{"$ref":"#/$defs/d"},{}]},{"type":"string"},{"$ref":"#/$defs/d"}]}`,
		"if":    `{` + defs + `,"allOf":[{"if":{"$ref":"#/$defs/d"},"then":{},"else":{"anyOf":[{"$ref":"#/$defs/d"},{}]}},{"$ref":"#/$defs/d"}]}`,
	}
	bad := map[string]interface{}{"p": 1.0, "q": "x", "r": 2.0}
	for name, raw := range schemas {
		var v interface{} = bad
		if name == "contains" {
			v = []interface{}{bad, map[string]interface{}{"p": "s", "q": 1.0, "r": true}}
		}
		sch := mk(raw)
		if diff, issues := r111gwfvBoth(v, sch); diff != "" || issues == 0 {
			t.Errorf("%s: diff %q, %d issues", name, diff, issues)
		}
	}
	// Pin the replays: the second and third application each report the
	// three violations of the definition, intact.
	got := ajvCollect(bad, mk(schemas["anyOf"]), nil, "data", ajvOptions{})
	want := []string{"data/p must be string", "data/q must be number", "data/r must be boolean"}
	if len(got) != 6 {
		t.Fatalf("anyOf: %d issues %q, want the 3 violations twice", len(got), got)
	}
	for i, g := range got {
		if g != want[i%3] {
			t.Errorf("anyOf issue %d = %q, want %q", i, g, want[i%3])
		}
	}
	got = ajvCollect(bad, mk(schemas["alias"]), nil, "data", ajvOptions{})
	wantAlias := []string{"data must be string", want[0], want[1], want[2]}
	if strings.Join(got, "|") != strings.Join(wantAlias, "|") {
		t.Errorf("alias: got %q, want %q", got, wantAlias)
	}
	got = ajvCollect(bad, mk(schemas["shifted-anyOf"]), nil, "data", ajvOptions{})
	wantShifted := []string{"data must be string", "data must be array", want[0], want[1], want[2], want[0], want[1], want[2]}
	if strings.Join(got, "|") != strings.Join(wantShifted, "|") {
		t.Errorf("shifted-anyOf: got %q, want %q", got, wantShifted)
	}
}
