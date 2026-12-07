package workflow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Named regression tests for the r110wfv fixes to the serializable input
// validator (ValidateSerializableToolInput / ajvWalker). Each fails at
// 8486637f4 (before round 110) or at 2abb0856e (the first round-110 commit),
// as its comment says.

// r110wfvValidate runs ValidateSerializableToolInput under the matrix
// watchdog and returns "" for valid, the issue text otherwise, or
// "panic: ..." / "hang: ...".
func r110wfvValidate(sch map[string]interface{}, in interface{}) string {
	res, _ := r110wfvGuard(func() r110wfvResult { return r110wfvCurrent(sch, in) })
	switch res.class {
	case "valid":
		return ""
	case "panic", "hang":
		return res.class + ": " + res.text
	}
	return strings.TrimPrefix(res.text, "workflow: invalid input for t: ")
}

// A MarshalJSON that panics was read through jsonString in enum / const /
// uniqueItems and crashed the caller (8486637f4: panic "r110wfv marshal
// panic"; v0.5.2 compared with reflect.DeepEqual there and did not panic, so
// high). The input cannot be serialized across the durable boundary, so it is
// an issue at its path, whatever the schema (8486637f4 accepted it under {}).
func TestR110wfvMarshalerPanicIsAnIssue(t *testing.T) {
	schemas := []map[string]interface{}{
		{"enum": []interface{}{1, "a"}},
		{"const": map[string]interface{}{"a": 1}},
		{},
		{"type": "object"},
		{"type": "array", "uniqueItems": true},
	}
	inputs := []struct {
		in   interface{}
		path string
	}{
		{r110wfvPanicMarshaler{}, "data"},
		{map[string]interface{}{"x": r110wfvPanicMarshaler{}}, "data/x"},
		{[]interface{}{1, r110wfvPanicMarshaler{}, r110wfvPanicMarshaler{}}, "data/1"},
		{map[string]interface{}{"a/b": []interface{}{map[r110wfvTextKey]int{}, &r110wfvPanicMarshaler{}}}, "data/a~1b/1"},
	}
	for i, sch := range schemas {
		for j, c := range inputs {
			got := r110wfvValidate(sch, c.in)
			want := c.path + " must be JSON-encodable (encoding "
			if !strings.HasPrefix(got, want) {
				t.Errorf("schema %d input %d: got %q, want an issue starting %q", i, j, got, want)
			}
		}
	}
}

// r110wfvRecursive is a schema whose node is an object with an optional
// property x of the same schema.
func r110wfvRecursive() map[string]interface{} {
	return map[string]interface{}{
		"$defs": map[string]interface{}{"n": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"$ref": "#/$defs/n"}}}},
		"$ref":  "#/$defs/n",
	}
}

func r110wfvNest(depth int, leaf interface{}) interface{} {
	v := leaf
	for i := 0; i < depth; i++ {
		v = map[string]interface{}{"x": v}
	}
	return v
}

// The 64-hop cap of the walk (maxRefDepth) also counted data levels, and the
// walk was the only validator after 5651255bb dropped the generic one: data
// nested more than 64 levels below a recursive schema was not checked, and an
// invalid input was ACCEPTED (8486637f4: valid for depth 100; v0.5.2 rejected
// it). A validation decision failing open: high.
//
// The cost is counted in schema applications and bytes allocated, not in
// seconds (a starved CI runner took more than the former 1 s per-case bound
// for the deepest inputs; depth 9990 takes 0.4 s locally under -race): the
// walk stays linear in the depth, so 9990 levels may cost at most 12x what
// 1000 levels cost (10x the input) in steps and in bytes.
func TestR110wfvDeepDataIsValidated(t *testing.T) {
	type cost struct {
		steps int
		alloc uint64
	}
	costs := map[int]cost{}
	for _, d := range []int{63, 64, 65, 100, 1000, 5000, 9990} {
		bad := r110wfvNest(d, map[string]interface{}{"x": 1})
		res, c := r110wfvGuard(func() r110wfvResult { return r110wfvCurrentCapped(r110wfvRecursive(), bad) })
		costs[d] = cost{c.steps, c.alloc}
		got := strings.TrimPrefix(res.text, "workflow: invalid input for t: ")
		if res.class == "valid" {
			got = ""
		}
		want := "data" + strings.Repeat("/x", d+1) + " must be object"
		if got != want {
			t.Errorf("depth %d: got %.120q..., want %.120q...", d, got, want)
		}
		if o := c.over(); o != "" {
			t.Errorf("depth %d: %s", d, o)
		}
		if got := r110wfvValidate(r110wfvRecursive(), r110wfvNest(d, map[string]interface{}{})); got != "" {
			t.Errorf("depth %d valid input: got %.200q", d, got)
		}
	}
	base, deep := costs[1000], costs[9990]
	if base.steps == 0 || deep.steps > 12*base.steps {
		t.Errorf("depth 9990 took %d steps, depth 1000 %d: the walk is not linear in the depth", deep.steps, base.steps)
	}
	if deep.alloc > 12*base.alloc+(1<<20) {
		t.Errorf("depth 9990 allocated %d bytes, depth 1000 %d: not linear in the depth", deep.alloc, base.alloc)
	}
}

type r110wfvRegStruct struct {
	A int    `json:"a"`
	B string `json:"b,omitempty"`
}

// The walk took a struct, a pointer, a typed map or slice for a leaf, so
// "type": "object" / "array" rejected them (8486637f4: "data must be
// object" for a *struct). v0.5.2 read them by reflection as objects and
// arrays, TS Ajv validates the JSON value, and Tool.ValidateInput (the
// validator ResolveSerializableTools installs) already validates the JSON
// form (jsonValueOf). The verdict is the v0.5.2 oracle's on the JSON form.
func TestR110wfvValidatesJSONForm(t *testing.T) {
	m := map[string]interface{}{"a": 1.0}
	cases := []struct {
		name string
		in   interface{}
		sch  map[string]interface{}
	}{
		{"struct", r110wfvRegStruct{A: 1}, map[string]interface{}{"type": "object", "required": []interface{}{"a"}, "properties": map[string]interface{}{"a": map[string]interface{}{"type": "integer"}}}},
		{"ptr-struct", &r110wfvRegStruct{A: 1}, map[string]interface{}{"type": "object", "required": []interface{}{"a"}}},
		{"ptr-struct-missing", &r110wfvRegStruct{A: 1}, map[string]interface{}{"type": "object", "required": []interface{}{"b"}}},
		{"ptr-map", &m, map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number", "maximum": 0}}}},
		{"typed-map", map[string]string{"k": "v"}, map[string]interface{}{"type": "object", "additionalProperties": map[string]interface{}{"type": "string"}}},
		{"typed-slice", []string{"a", "a"}, map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "uniqueItems": true}},
		{"nested-ptr", map[string]interface{}{"x": &r110wfvRegStruct{A: 2}}, map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"const": 2}}}}}},
		{"time", time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC), map[string]interface{}{"type": "string"}},
		{"raw-message", json.RawMessage(`{"a":[1,2]}`), map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "array", "maxItems": 1}}}},
	}
	for _, c := range cases {
		got := r110wfvValidate(c.sch, c.in)
		jv, err := jsonValueOf(c.in)
		if err != nil {
			t.Fatalf("%s: jsonValueOf: %v", c.name, err)
		}
		old := r110wfvOracle(c.sch, jv)
		if (got == "") != (old.class == "valid") {
			t.Errorf("%s: current %q, v0.5.2 on the JSON form %s %q", c.name, got, old.class, old.text)
		}
	}
	// The struct and pointer cases agree with v0.5.2 on the Go value itself as
	// well, except where encoding/json and reflection disagree: an omitempty
	// field holding its zero value is absent from what gets serialized (v0.5.2
	// read it as present).
	for _, i := range []int{0, 1, 2, 3} {
		c := cases[i]
		got := r110wfvValidate(c.sch, c.in)
		old := r110wfvOracle(c.sch, c.in)
		agree := (got == "") == (old.class == "valid")
		if agree == (c.name == "ptr-struct-missing") {
			t.Errorf("%s: current %q, v0.5.2 %s %q", c.name, got, old.class, old.text)
		}
	}
}

// A local "$ref" pointer that does not resolve was skipped, so the input
// passed (8486637f4: valid). Ajv fails to compile the schema (MissingRefError
// "can't resolve reference #/$defs/nope from id #") and v0.5.2 rejected the
// input ("$ref ... not found").
func TestR110wfvUnresolvableLocalRef(t *testing.T) {
	for _, ref := range []string{"#/$defs/nope", "#/properties/x/items", "#/allOf/3", "#/definitions/a~1b"} {
		sch := map[string]interface{}{"$ref": ref, "properties": map[string]interface{}{"x": map[string]interface{}{}}, "allOf": []interface{}{map[string]interface{}{}}}
		want := "can't resolve reference " + ref + " from id #"
		if got := r110wfvValidate(sch, map[string]interface{}{"x": 1}); got != want {
			t.Errorf("%s: got %q, want %q", ref, got, want)
		}
		if old := r110wfvOracle(sch, map[string]interface{}{"x": 1}); old.class != "invalid" {
			t.Errorf("%s: v0.5.2 %s, want invalid (the oracle disagrees with the premise)", ref, old.class)
		}
	}
	// A reference that is not a JSON pointer into the document is not followed
	// and is not an error (v0.5.2 alike).
	for _, ref := range []string{"https://example.com/x.json", "#frag", "other.json#/a"} {
		if got := r110wfvValidate(map[string]interface{}{"$ref": ref}, 1.0); got != "" {
			t.Errorf("%s: got %q, want valid", ref, got)
		}
	}
}

// A schema DAG with two "$ref"s to the next level at every level has no loop
// and takes 2^n steps: 8486637f4 hung on 60 levels (and v0.5.2 too). The step
// budget ends it with one issue.
func TestR110wfvExponentialRefDAGEnds(t *testing.T) {
	sch := r110wfvJS(r110wfvDoubling(60))()
	for _, in := range []interface{}{nil, "a", map[string]interface{}{"a": 1.0}} {
		if got := r110wfvValidate(sch, in); got != "data is too deeply nested or too complex to validate" {
			t.Errorf("%v: got %q", in, got)
		}
	}
	// 12 levels (4096 paths) is ordinary work and ends with a verdict.
	small := r110wfvJS(r110wfvDoubling(12))()
	if got := r110wfvValidate(small, map[string]interface{}{}); got != "" {
		t.Errorf("12 levels: got %q", got)
	}
	if got := r110wfvValidate(small, "a"); !strings.HasPrefix(got, "data must be object") {
		t.Errorf("12 levels, string: got %.100q", got)
	}
}

type r110wfvRegItem struct{ A, B, C, D, E, F, G, H, I, J int }

// The step budget counted one value for a subtree that the input view
// encoded (a struct, a typed slice), so a large ordinary input of structs
// under a combinator was "too complex to validate" (2abb0856e: rejected
// 100,000 structs under anyOf; v0.5.2 and 8486637f4 accepted them). Each large
// ordinary input here gets v0.5.2's verdict.
func TestR110wfvLargeInputsNotTooComplex(t *testing.T) {
	if testing.Short() || r110wfvRace {
		t.Skip("large inputs: run without -race (one goroutine, about 15 s under the race detector)")
	}
	props := map[string]interface{}{}
	for _, k := range []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"} {
		props[k] = map[string]interface{}{"type": "integer"}
	}
	item := map[string]interface{}{"type": "object", "properties": props}
	arr := map[string]interface{}{"type": "array", "items": item}
	structs := make([]r110wfvRegItem, 100000)
	generic := make([]interface{}, 100000)
	for i := range generic {
		m := map[string]interface{}{}
		for k := range props {
			m[k] = float64(i)
		}
		generic[i] = m
	}
	badGeneric := append([]interface{}{}, generic...)
	badGeneric[99999] = map[string]interface{}{"A": "x"}
	var branches []interface{}
	for i := 0; i < 49; i++ {
		branches = append(branches, map[string]interface{}{"type": "object", "required": []interface{}{fmt.Sprintf("k%d", i)}})
	}
	branches = append(branches, map[string]interface{}{"type": "integer"})
	wide := map[string]interface{}{"type": "array", "items": map[string]interface{}{"anyOf": branches}}
	nums := make([]interface{}, 10000)
	for i := range nums {
		nums[i] = float64(i)
	}
	cases := []struct {
		name string
		sch  map[string]interface{}
		in   interface{}
	}{
		{"100k-generic", arr, generic},
		{"100k-generic-bad-last", arr, badGeneric},
		{"100k-structs", arr, structs},
		{"100k-structs-anyOf", map[string]interface{}{"anyOf": []interface{}{arr}}, structs},
		{"100k-structs-allOf", map[string]interface{}{"allOf": []interface{}{arr, map[string]interface{}{"maxItems": 200000}}}, structs},
		{"100k-structs-in-struct", map[string]interface{}{"anyOf": []interface{}{map[string]interface{}{"properties": map[string]interface{}{"V": arr}}}}, struct{ V []r110wfvRegItem }{structs}},
		{"5000-deep-recursive", r110wfvRecursive(), r110wfvNest(5000, map[string]interface{}{})},
		{"9990-deep-recursive", r110wfvRecursive(), r110wfvNest(9990, map[string]interface{}{})},
		{"anyOf50-10k", wide, nums},
	}
	for _, c := range cases {
		def := SerializableToolDef{Name: "t", Parameters: c.sch}
		_, err := ValidateSerializableToolInput(def, c.in)
		old := r110wfvOracle(c.sch, c.in)
		if (err == nil) != (old.class == "valid") || (err != nil && strings.Contains(err.Error(), "too complex")) {
			t.Errorf("%s: current %v, v0.5.2 %s", c.name, err, old.class)
		}
	}
}

// The input view shares the caller's generic maps and slices and replaces
// only the paths down to a struct, a pointer or a typed value: it must never
// write to the caller's input, and the value returned is the (defaulted)
// input, not the view.
func TestR110wfvViewDoesNotMutateOrAlias(t *testing.T) {
	st := &r110wfvRegStruct{A: 1}
	inner := []interface{}{1.0, st, map[string]string{"k": "v"}}
	in := map[string]interface{}{"x": inner, "y": map[string]interface{}{"z": st}, "n": 2.0}
	sch := map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"x": map[string]interface{}{"type": "array", "items": map[string]interface{}{"anyOf": []interface{}{map[string]interface{}{"type": "number"}, map[string]interface{}{"type": "object"}}}},
		"y": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"z": map[string]interface{}{"type": "object", "required": []interface{}{"a"}}}},
	}}
	before := fmt.Sprintf("%#v %#v %#v", in, inner, *st)
	out, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t", Parameters: sch}, in)
	if err != nil {
		t.Fatal(err)
	}
	if after := fmt.Sprintf("%#v %#v %#v", in, inner, *st); after != before {
		t.Fatalf("input changed:\n%s\n%s", before, after)
	}
	om, _ := out.(map[string]interface{})
	if om == nil || reflect.TypeOf(om["y"].(map[string]interface{})["z"]) != reflect.TypeOf(st) {
		t.Fatalf("returned value is not the caller's input: %#v", out)
	}
}

// A nil map[string]interface{} / []interface{} encodes as null, as a typed nil
// map or slice already did in the input view of 2abb0856e; the walk took the
// generic ones for an empty object / array (f6a57c118: valid against
// "type": "object"). Low.
func TestR110wfvNilGenericContainerIsNull(t *testing.T) {
	cases := []struct {
		in   interface{}
		sch  map[string]interface{}
		want string
	}{
		{map[string]interface{}(nil), map[string]interface{}{"type": "object"}, "data must be object"},
		{[]interface{}(nil), map[string]interface{}{"type": "array"}, "data must be array"},
		{map[string]interface{}{"x": []interface{}(nil)}, map[string]interface{}{"properties": map[string]interface{}{"x": map[string]interface{}{"type": "array"}}}, "data/x must be array"},
		{[]string(nil), map[string]interface{}{"type": "array"}, "data must be array"},
		{map[string]interface{}(nil), map[string]interface{}{"type": "null"}, ""},
	}
	for i, c := range cases {
		if got := r110wfvValidate(c.sch, c.in); got != c.want {
			t.Errorf("case %d: got %q, want %q", i, got, c.want)
		}
	}
}
