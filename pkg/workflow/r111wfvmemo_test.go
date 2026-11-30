package workflow

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

// r111wfvmemoBackstop is the one issue of a walk a backstop ended.
const r111wfvmemoBackstop = "data is too deeply nested or too complex to validate"

// r111wfvmemoRun is ajvCollect joined into one comparable string.
func r111wfvmemoRun(v interface{}, sch map[string]interface{}, hint interface{}, opt ajvOptions) string {
	return strings.Join(ajvCollect(v, sch, hint, "data", opt), "\x00")
}

// r111wfvmemoSchema decodes a schema and its order hint as a definition's
// UnmarshalJSON does.
func r111wfvmemoSchema(t testing.TB, raw string) (map[string]interface{}, interface{}) {
	t.Helper()
	var sch map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &sch); err != nil {
		t.Fatalf("schema %s: %v", raw, err)
	}
	hint, _ := jsonorder.Parse([]byte(raw))
	return sch, hint
}

// r111wfvmemoSame requires the memo on and off to give the same issues, and
// returns them.
func r111wfvmemoSame(t *testing.T, v interface{}, sch map[string]interface{}, hint interface{}) string {
	t.Helper()
	on := r111wfvmemoRun(v, sch, hint, ajvOptions{})
	off := r111wfvmemoRun(v, sch, hint, ajvOptions{memoOff: true})
	if on != off {
		t.Fatalf("memo on %q, off %q", on, off)
	}
	return on
}

// TestR111wfvmemoSkipDependentNotStored: S applied to the object first inside
// Y (Y active: S's "not" skips Y and so fails) and then from the root (Y not
// active: S's "not" walks Y, which fails, so S passes). An entry stored for
// the first walk, which skipped a repeat, would replay its issue for the
// second (storeMemo's clean condition).
func TestR111wfvmemoSkipDependentNotStored(t *testing.T) {
	sch, hint := r111wfvmemoSchema(t, `{"$defs":{"Y":{"type":"string","allOf":[{"$ref":"#/$defs/S"}]},"S":{"not":{"$ref":"#/$defs/Y"}}},"allOf":[{"$ref":"#/$defs/Y"},{"$ref":"#/$defs/S"}]}`)
	got := r111wfvmemoSame(t, map[string]interface{}{}, sch, hint)
	if want := "data must be string\x00data must NOT be valid"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestR111wfvmemoKeyHasPath: one container shared by two properties under the
// same "$ref" target gives an issue at each path (the path is part of the key).
func TestR111wfvmemoKeyHasPath(t *testing.T) {
	sch, hint := r111wfvmemoSchema(t, `{"$defs":{"D":{"type":"string"}},"properties":{"a":{"$ref":"#/$defs/D"},"b":{"$ref":"#/$defs/D"}}}`)
	shared := map[string]interface{}{"k": 1.0}
	got := r111wfvmemoSame(t, map[string]interface{}{"a": shared, "b": shared}, sch, hint)
	if want := "data/a must be string\x00data/b must be string"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// Two paths of the same length that end alike (the key holds the length
	// and the last bytes; the entry's whole path decides).
	long := strings.Repeat("z", 2*ajvMemoTail)
	sch, hint = r111wfvmemoSchema(t, `{"$defs":{"D":{"type":"string"}},"properties":{"a`+long+`":{"$ref":"#/$defs/D"},"b`+long+`":{"$ref":"#/$defs/D"}}}`)
	got = r111wfvmemoSame(t, map[string]interface{}{"a" + long: shared, "b" + long: shared}, sch, hint)
	if want := "data/a" + long + " must be string\x00data/b" + long + " must be string"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// The same container at two array positions.
	sch, hint = r111wfvmemoSchema(t, `{"$defs":{"D":{"required":["z"]}},"items":{"allOf":[{"$ref":"#/$defs/D"},{"$ref":"#/$defs/D"}]}}`)
	got = r111wfvmemoSame(t, []interface{}{shared, shared}, sch, hint)
	if want := strings.Repeat(`data/0 is missing required property "z"`+"\x00", 2) + strings.Repeat(`data/1 is missing required property "z"`+"\x00", 2); got+"\x00" != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestR111wfvmemoEvaluatedNested: X is evaluated for unevaluatedProperties
// (unevaluatedItems) once as the schema that holds the keyword and once
// nested under the root's, where its own keyword marks every property (item)
// evaluated (Ajv). An evaluated-properties result reused across the two would
// report b (index 1) as unevaluated.
func TestR111wfvmemoEvaluatedNested(t *testing.T) {
	const d = `"$schema":"https://json-schema.org/draft/2020-12/schema",`
	sch, hint := r111wfvmemoSchema(t, `{`+d+`"$defs":{"X":{"properties":{"a":{}},"unevaluatedProperties":true}},"allOf":[{"$ref":"#/$defs/X"}],"unevaluatedProperties":false}`)
	if got := r111wfvmemoSame(t, map[string]interface{}{"a": 1.0, "b": 2.0}, sch, hint); got != "" {
		t.Fatalf("properties: got %q, want valid", got)
	}
	sch, hint = r111wfvmemoSchema(t, `{`+d+`"$defs":{"X":{"prefixItems":[{}],"unevaluatedItems":true}},"allOf":[{"$ref":"#/$defs/X"}],"unevaluatedItems":false}`)
	if got := r111wfvmemoSame(t, []interface{}{1.0, 2.0}, sch, hint); got != "" {
		t.Fatalf("items: got %q, want valid", got)
	}
}

// r111wfvmemoDataDoubling is a schema that doubles through a property at every
// level (two allOf branches each apply the next level to property x), over
// an array of such chains.
func r111wfvmemoDataDoubling(levels int) map[string]interface{} {
	return r111wfvSchemaOf(strings.Replace(r111wfvDataDoubling(levels), `"$ref":"#/$defs/d0"}`, `"type":"array","items":{"$ref":"#/$defs/d0"}}`, 1))
}

// r111wfvmemoSteps validates in through the public entry and returns the
// issues and the steps the walk counted (replays included), with the
// stores and replays.
func r111wfvmemoSteps(sch map[string]interface{}, in interface{}) (got string, steps, stores, hits int, d time.Duration) {
	ajvHook = func(ev ajvEvent) {
		switch ev.kind {
		case 's', 'h':
			steps = ev.steps
			if ev.kind == 'h' {
				hits++
			}
		case 'm':
			stores++
		}
	}
	defer func() { ajvHook = nil }()
	start := time.Now()
	_, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t", Parameters: sch}, in)
	d = time.Since(start)
	if err != nil {
		got = strings.TrimPrefix(err.Error(), r110wfvPrefix)
	}
	return got, steps, stores, hits, d
}

// TestR111wfvmemoDataDoublingLinear: the schema that doubles through a property
// at every level (22 levels; was TestR111wfvDataEdgeDoublingIsBounded, ended
// only by the per-call budget as "too complex", 22 to 30 s for 23,001
// values) validates in steps linear in the input, with the verdict; an
// invalid leaf, whose issue doubles at every level, still ends at the budget
// (the replay charges the issues it copies).
func TestR111wfvmemoDataDoublingLinear(t *testing.T) {
	sch := r111wfvmemoDataDoubling(22)
	for _, chains := range []int{1000, 4348} { // 23,001 and 100,005 values
		in := make([]interface{}, chains)
		for i := range in {
			in[i] = r110wfvNest(22, "s")
		}
		values := chains*23 + 1
		got, steps, stores, hits, d := r111wfvmemoSteps(sch, in)
		t.Logf("data doubling, 22 levels, %d values: %v, %d steps (%.1f per value), %d stores, %d replays", values, d, steps, float64(steps)/float64(values), stores, hits)
		if got != "" {
			t.Errorf("%d values: %.200q, want valid", values, got)
		}
		if steps > 8*values {
			t.Errorf("%d values: %d steps, want at most 8 per value", values, steps)
		}
		if stores > steps {
			t.Errorf("%d values: %d memo entries for %d steps", values, stores, steps)
		}
		if d > 60*time.Second {
			t.Errorf("%d values: took %v", values, d)
		}
	}
	// An invalid leaf in every chain: the issue list doubles per level, so the
	// replays' charge ends the walk at the budget, as without the memo.
	in := make([]interface{}, 1000)
	for i := range in {
		in[i] = r110wfvNest(22, 5.0)
	}
	got, steps, _, _, d := r111wfvmemoSteps(sch, in)
	t.Logf("data doubling, invalid leaves, 23,001 values: %v, %d steps", d, steps)
	if got != r111wfvmemoBackstop || d > 60*time.Second {
		t.Errorf("invalid leaves: %.200q in %v", got, d)
	}
	// One short chain with a bad leaf gets every issue Ajv reports (2^levels).
	small := r111wfvmemoDataDoubling(6)
	g := r111wfvmemoSame(t, []interface{}{r110wfvNest(6, 5.0)}, small, nil)
	if n := strings.Count(g, "\x00") + 1; n != 64 || !strings.HasPrefix(g, "data/0"+strings.Repeat("/x", 6)+" must be string") {
		t.Errorf("6 levels, bad leaf: %d issues: %.100q", n, g)
	}
}

// r111wfvmemoGen builds random schemas and values biased toward what the memo
// keys on: subschemas shared through "$ref" (loops included) and Go map
// sharing, values shared at several positions, and the keywords whose result
// another keyword consumes (unevaluated*, oneOf, anyOf, not, if, contains,
// dependentSchemas).
type r111wfvmemoGen struct {
	r      *rand.Rand
	defs   int
	shared []interface{}
}

func (g *r111wfvmemoGen) ref() string {
	return fmt.Sprintf(`{"$ref":"#/$defs/d%d"}`, g.r.Intn(g.defs))
}

func (g *r111wfvmemoGen) schema(depth int) string {
	r := g.r
	if depth <= 0 || r.Intn(6) == 0 {
		switch r.Intn(6) {
		case 0:
			return g.ref()
		case 1:
			return []string{"true", "false"}[r.Intn(2)]
		case 2:
			return `{"type":"` + []string{"string", "object", "array", "number", "integer", "null"}[r.Intn(6)] + `"}`
		case 3:
			return `{"required":["` + []string{"a", "b", "x"}[r.Intn(3)] + `"]}`
		case 4:
			return `{"enum":[1,"a",{"a":1},[]]}`
		}
		return `{}`
	}
	var kw []string
	add := func(k, v string) { kw = append(kw, `"`+k+`":`+v) }
	sub := func() string { return g.schema(depth - 1) }
	list := func() string {
		n := 1 + r.Intn(3)
		parts := make([]string, n)
		for i := range parts {
			if r.Intn(2) == 0 {
				parts[i] = g.ref()
			} else {
				parts[i] = sub()
			}
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	for _, k := range r.Perm(22)[:1+r.Intn(4)] {
		switch k {
		case 0:
			add("type", `"`+[]string{"string", "object", "array", "number", "integer"}[r.Intn(5)]+`"`)
		case 1:
			add("properties", `{"a":`+sub()+`,"x":`+sub()+`}`)
		case 2:
			add("items", sub())
		case 3:
			add("prefixItems", list())
		case 4:
			add("additionalProperties", sub())
		case 5:
			add("required", `["a","x"]`)
		case 6:
			add("const", []string{`1`, `"a"`, `{}`, `[]`}[r.Intn(4)])
		case 7:
			add("minimum", "1")
		case 8:
			add("anyOf", list())
		case 9:
			add("oneOf", list())
		case 10:
			add("allOf", list())
		case 11:
			add("not", sub())
		case 12:
			add("if", sub())
			add("then", sub())
			add("else", sub())
		case 13:
			add("$ref", fmt.Sprintf(`"#/$defs/d%d"`, r.Intn(g.defs)))
		case 14:
			add("contains", sub())
			if r.Intn(2) == 0 {
				add("minContains", "2")
				add("maxContains", "3")
			}
		case 15:
			add("unevaluatedProperties", sub())
		case 16:
			add("unevaluatedItems", sub())
		case 17:
			add("dependentSchemas", `{"a":`+sub()+`}`)
		case 18:
			add("propertyNames", `{"maxLength":1}`)
		case 19:
			add("patternProperties", `{"^b":`+sub()+`}`)
		case 20:
			add("minItems", "2")
		case 21:
			add("additionalItems", sub())
		}
	}
	return "{" + strings.Join(kw, ",") + "}"
}

func (g *r111wfvmemoGen) value(depth int) interface{} {
	r := g.r
	if len(g.shared) > 0 && r.Intn(4) == 0 {
		return g.shared[r.Intn(len(g.shared))]
	}
	if depth <= 0 || r.Intn(4) == 0 {
		return []interface{}{nil, true, 1.0, 2.5, "a", "bb", 0.0}[r.Intn(7)]
	}
	var v interface{}
	if r.Intn(2) == 0 {
		m := map[string]interface{}{}
		for _, k := range []string{"a", "b", "x", "bc"} {
			if r.Intn(2) == 0 {
				m[k] = g.value(depth - 1)
			}
		}
		v = m
	} else {
		s := make([]interface{}, r.Intn(4))
		for i := range s {
			s[i] = g.value(depth - 1)
		}
		v = s
	}
	if r.Intn(2) == 0 {
		g.shared = append(g.shared, v)
	}
	return v
}

// pair returns one random schema (with its hint, or nil when maps are shared
// in Go) and value.
func (g *r111wfvmemoGen) pair(t testing.TB) (map[string]interface{}, interface{}, interface{}, string) {
	g.defs = 1 + g.r.Intn(4)
	g.shared = nil
	defs := make([]string, g.defs)
	for i := range defs {
		defs[i] = fmt.Sprintf(`"d%d":%s`, i, g.schema(3))
	}
	draft := ""
	if g.r.Intn(2) == 0 {
		draft = `"$schema":"https://json-schema.org/draft/2020-12/schema",`
	}
	root := g.schema(3)
	if root == "true" || root == "false" || !strings.HasPrefix(root, "{") {
		root = "{}"
	}
	body := strings.TrimPrefix(root, "{")
	sep := ","
	if body == "}" {
		sep = ""
	}
	raw := "{" + draft + `"$defs":{` + strings.Join(defs, ",") + "}" + sep + body
	sch, hint := r111wfvmemoSchema(t, raw)
	if g.r.Intn(4) == 0 {
		// Go-level sharing: one def's map placed under two more keywords.
		d, _ := sch["$defs"].(map[string]interface{})
		m, _ := d["d0"].(map[string]interface{})
		if m != nil {
			sch["allOf"] = []interface{}{m, m}
			sch["properties"] = map[string]interface{}{"a": m, "x": m}
			hint = nil
			raw += " +shared-maps"
		}
	}
	return sch, hint, g.value(4), raw
}

// r111wfvmemoCompare runs one pair with the memo on and off. A walk without
// the memo that ran out of the step budget alone is rerun with a budget it
// does not reach: the memo saves steps, so it may finish where that walk ran
// out, and then must give what an unbounded walk gives. It returns how the
// pair was settled.
func r111wfvmemoCompare(t testing.TB, sch map[string]interface{}, hint, v interface{}, raw string) string {
	on := r111wfvmemoRun(v, sch, hint, ajvOptions{})
	off := r111wfvmemoRun(v, sch, hint, ajvOptions{memoOff: true})
	if on == off {
		return "same"
	}
	if off == r111wfvmemoBackstop {
		lifted := r111wfvmemoRun(v, sch, hint, ajvOptions{memoOff: true, budget: 1 << 24})
		if lifted == on {
			return "budget"
		}
		t.Errorf("schema %s\nvalue %s\nmemo on %q\noff (budget) %q, off with a lifted budget %q", raw, r111wfvmemoJSON(v), on, off, lifted)
		return "diff"
	}
	t.Errorf("schema %s\nvalue %s\nmemo on %q\nmemo off %q", raw, r111wfvmemoJSON(v), on, off)
	return "diff"
}

func r111wfvmemoJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%T", v)
	}
	return string(b)
}

// TestR111wfvmemoEquivalence: 20,000 seeded random (schema, value) pairs give
// byte-identical issues (verdict, order, text) with the memo on and off.
func TestR111wfvmemoEquivalence(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	g := &r111wfvmemoGen{r: rand.New(rand.NewSource(111))}
	counts := map[string]int{}
	hits := 0
	ajvHook = func(ev ajvEvent) {
		if ev.kind == 'h' {
			hits++
		}
	}
	defer func() { ajvHook = nil }()
	for i := 0; i < n && !t.Failed(); i++ {
		sch, hint, v, raw := g.pair(t)
		counts[r111wfvmemoCompare(t, sch, hint, v, raw)]++
	}
	t.Logf("r111wfvmemo: %d pairs: %v; %d memo replays", n, counts, hits)
	if hits < n/10 {
		t.Errorf("only %d replays in %d pairs: the generator does not exercise the memo", hits, n)
	}
}

// FuzzValidateMemoEquivalence is TestR111wfvmemoEquivalence as a fuzz target:
// the input seeds the generator.
func FuzzValidateMemoEquivalence(f *testing.F) {
	for _, s := range []uint64{1, 2, 3, 111, 4242} {
		b := make([]byte, 8)
		binary.LittleEndian.PutUint64(b, s)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var seed int64
		for i, c := range data {
			seed ^= int64(c) << (8 * (i % 8))
		}
		g := &r111wfvmemoGen{r: rand.New(rand.NewSource(seed))}
		sch, hint, v, raw := g.pair(t)
		r111wfvmemoCompare(t, sch, hint, v, raw)
	})
}

// TestR111wfvmemoWalkDeterministic: the walk is a function of its inputs (the
// premise of storeMemo's argument): the same validation gives the same event
// sequence every time. evaluatedProps walked dependentSchemas in map order
// with an early return, so which subschemas it entered varied from run to
// run (c8dce8dba).
func TestR111wfvmemoWalkDeterministic(t *testing.T) {
	sch, hint := r111wfvmemoSchema(t, `{"$schema":"https://json-schema.org/draft/2020-12/schema","dependentSchemas":{"a":{"unevaluatedProperties":true},"b":{"unevaluatedProperties":true},"c":{"unevaluatedProperties":true},"d":{"unevaluatedProperties":true},"e":{"unevaluatedProperties":true},"f":{"unevaluatedProperties":true}},"unevaluatedProperties":false}`)
	in := map[string]interface{}{"a": 1.0, "b": 1.0, "c": 1.0, "d": 1.0, "e": 1.0, "f": 1.0}
	var trace []string
	ajvHook = func(ev ajvEvent) {
		trace = append(trace, fmt.Sprintf("%c%d/%x", ev.kind, ev.depth, ev.key.sch))
	}
	defer func() { ajvHook = nil }()
	first := ""
	for i := 0; i < 30; i++ {
		trace = trace[:0]
		if got := r111wfvmemoRun(in, sch, hint, ajvOptions{}); got != "" {
			t.Fatalf("got %q, want valid", got)
		}
		s := strings.Join(trace, " ")
		if i == 0 {
			first = s
		} else if s != first {
			t.Fatalf("run %d walked differently:\n%s\nfirst:\n%s", i, s, first)
		}
	}
}
