package workflow

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// Reference verdicts for the keywords and schema forms v0.5.2 lacks, from the
// JSON Schema semantics the TS implementation applies (Ajv / Ajv2020 with
// allErrors, strict: false, validateFormats: false; ai/packages/workflow/src/
// serializable-schema.ts createInputSchema). The matrix (r110wfvTSExpect)
// cites these groups by id for every cell where the oracle cannot be the
// reference. Each case is run through ValidateSerializableToolInput; Go
// inputs (struct, pointer, typed map / slice, time.Time) are validated as the
// JSON they encode to.

type r110wfvSemCase struct {
	schema map[string]interface{}
	value  interface{}
	valid  bool
}

// r110wfvSemS and r110wfvSemA are struct inputs (no omitempty: schema.ApplyDefaults
// turns a struct into a map of every field, see the CR of r110wfv).
type r110wfvSemS struct {
	X interface{} `json:"x"`
}

type r110wfvSemA struct {
	A interface{} `json:"a"`
}

const r110wfvDraft2020 = "https://json-schema.org/draft/2020-12/schema"

func r110wfvM(kv ...interface{}) map[string]interface{} {
	m := map[string]interface{}{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// r110wfvL returns a non-nil []interface{} (a nil one encodes as null).
func r110wfvL(v ...interface{}) []interface{} { return append([]interface{}{}, v...) }

// r110wfvSemanticsIDs returns the reference tables by id.
func r110wfvSemanticsIDs() map[string][]r110wfvSemCase {
	str := r110wfvM("type", "string")
	falseProp := r110wfvM("properties", r110wfvM("x", false))
	ite := r110wfvM("if", r110wfvM("type", "object"), "then", r110wfvM("required", r110wfvL("x")), "else", str)
	ite2 := r110wfvM("if", r110wfvM("minimum", 10), "then", r110wfvM("multipleOf", 2))
	deps := r110wfvM("dependencies", r110wfvM("x", r110wfvL("k1")))
	depsSchema := r110wfvM("dependencies", r110wfvM("x", r110wfvM("required", r110wfvL("y"))))
	depReq := r110wfvM("$schema", r110wfvDraft2020, "dependentRequired", r110wfvM("x", r110wfvL("k1")))
	depSch := r110wfvM("$schema", r110wfvDraft2020, "dependentSchemas", r110wfvM("x", r110wfvM("required", r110wfvL("k1"))))
	depSchProp := r110wfvM("$schema", r110wfvDraft2020, "dependentSchemas", r110wfvM("x", r110wfvM("properties", r110wfvM("x", str))))
	depSchFalse := r110wfvM("$schema", r110wfvDraft2020, "dependentSchemas", r110wfvM("x", false))
	contains := r110wfvM("contains", str)
	uProps := r110wfvM("$schema", r110wfvDraft2020, "properties", r110wfvM("a", r110wfvM()), "unevaluatedProperties", false)
	uPropsAllOf := r110wfvM("$schema", r110wfvDraft2020, "properties", r110wfvM("a", r110wfvM()), "allOf", r110wfvL(r110wfvM("properties", r110wfvM("b", r110wfvM()))), "unevaluatedProperties", false)
	uPropsSchema := r110wfvM("$schema", r110wfvDraft2020, "unevaluatedProperties", str)
	uPropsAnyOf := r110wfvM("$schema", r110wfvDraft2020, "anyOf", r110wfvL(r110wfvM("properties", r110wfvM("b", str), "required", r110wfvL("b")), r110wfvM("type", "object")), "unevaluatedProperties", false)
	uItems := r110wfvM("$schema", r110wfvDraft2020, "prefixItems", r110wfvL(r110wfvM()), "unevaluatedItems", false)
	uItemsAll := r110wfvM("$schema", r110wfvDraft2020, "items", r110wfvM("type", "number"), "unevaluatedItems", false)
	uItemsSchema := r110wfvM("$schema", r110wfvDraft2020, "prefixItems", r110wfvL(r110wfvM()), "unevaluatedItems", str)
	email := r110wfvM("type", "string", "format", "email")
	typedProps := map[string]interface{}{"type": "object", "properties": map[string]map[string]interface{}{"x": {"type": "string"}}}
	return map[string][]r110wfvSemCase{
		"sem/false-schema": {
			{falseProp, r110wfvM(), true},
			{falseProp, r110wfvM("x", 1.0), false},
			{falseProp, r110wfvM("x", nil), false},
			{falseProp, r110wfvM("y", 1.0), true},
			{falseProp, 1.0, true},
			{falseProp, r110wfvM("x", r110wfvSemA{A: 1}), false},
			{falseProp, &r110wfvSemS{X: "s"}, false},
			{r110wfvM("items", false), r110wfvL(), true},
			{r110wfvM("items", false), r110wfvL(1.0), false},
			{r110wfvM("anyOf", r110wfvL(false, str)), "a", true},
			{r110wfvM("anyOf", r110wfvL(false, str)), 1.0, false},
		},
		"sem/if-then-else": {
			{ite, r110wfvM("x", 1.0), true},
			{ite, r110wfvM(), false},
			{ite, "s", true},
			{ite, 1.0, false},
			{ite, nil, false},
			{ite, r110wfvSemS{X: 1}, true},
			{ite, &r110wfvSemA{A: 1}, false},
			{ite, time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC), true},
			{ite, []string{"a"}, false},
			{ite2, 12.0, true},
			{ite2, 13.0, false},
			{ite2, 5.0, true},
			{ite2, "a", true},
			{r110wfvM("then", str), 1.0, true},
			{r110wfvM("else", str), 1.0, true},
		},
		"sem/dependencies": {
			{deps, r110wfvM(), true},
			{deps, r110wfvM("x", 1.0), false},
			{deps, r110wfvM("x", 1.0, "k1", 2.0), true},
			{deps, r110wfvM("k1", 1.0), true},
			{deps, "str", true},
			{deps, r110wfvL(1.0), true},
			{deps, map[string]int{"x": 1}, false},
			{deps, r110wfvSemS{X: 1}, false},
			{depsSchema, r110wfvM("x", 1.0), false},
			{depsSchema, r110wfvM("x", 1.0, "y", 1.0), true},
			{depsSchema, r110wfvM("y", 1.0), true},
		},
		"sem/dependentRequired": {
			{depReq, r110wfvM(), true},
			{depReq, r110wfvM("x", 1.0), false},
			{depReq, r110wfvM("x", 1.0, "k1", nil), true},
			{depReq, r110wfvM("k1", 1.0), true},
			{depReq, 1.0, true},
			{depReq, nil, true},
			{depReq, map[string]string{"x": "a"}, false},
			{depReq, &r110wfvSemS{X: "a"}, false},
			// Not a draft-07 keyword: Ajv (non-2020) ignores it.
			{r110wfvM("dependentRequired", r110wfvM("x", r110wfvL("k1"))), r110wfvM("x", 1.0), true},
		},
		"sem/dependentSchemas": {
			{depSch, r110wfvM("x", 1.0), false},
			{depSch, r110wfvM("x", 1.0, "k1", 1.0), true},
			{depSch, r110wfvM(), true},
			{depSch, 1.0, true},
			{depSchProp, r110wfvM("x", 1.0), false},
			{depSchProp, r110wfvM("x", "s"), true},
			{depSchFalse, r110wfvM("x", 1.0), false},
			{depSchFalse, r110wfvM("y", 1.0), true},
			{depSch, r110wfvSemS{X: 1}, false},
			{r110wfvM("dependentSchemas", r110wfvM("x", false)), r110wfvM("x", 1.0), true},
		},
		"sem/contains": {
			{contains, r110wfvL("a"), true},
			{contains, r110wfvL(1.0), false},
			{contains, r110wfvL(), false},
			{contains, r110wfvL(1.0, "a"), true},
			{contains, "abc", true},
			{contains, r110wfvM("a", 1.0), true},
			{contains, []string{"a"}, true},
			{contains, []int{1}, false},
			{r110wfvM("contains", false), r110wfvL(1.0), false},
			{r110wfvM("contains", r110wfvM()), r110wfvL(), false},
			{r110wfvM("contains", r110wfvM()), r110wfvL(nil), true},
		},
		"sem/unevaluatedProperties": {
			{uProps, r110wfvM("a", 1.0), true},
			{uProps, r110wfvM("b", 1.0), false},
			{uProps, r110wfvM(), true},
			{uProps, "s", true},
			{uProps, 1.0, true},
			{uProps, r110wfvSemA{A: 1}, true},
			{uProps, r110wfvSemS{X: 1}, false},
			{uPropsAllOf, r110wfvM("a", 1.0, "b", 2.0), true},
			{uPropsAllOf, r110wfvM("c", 1.0), false},
			{uPropsSchema, r110wfvM("b", "s"), true},
			{uPropsSchema, r110wfvM("b", 1.0), false},
			// A failing anyOf branch evaluates nothing.
			{uPropsAnyOf, r110wfvM("b", 1.0), false},
			{uPropsAnyOf, r110wfvM("b", "s"), true},
		},
		"sem/unevaluatedItems": {
			{uItems, r110wfvL(1.0), true},
			{uItems, r110wfvL(1.0, 2.0), false},
			{uItems, r110wfvL(), true},
			{uItems, "s", true},
			{uItems, r110wfvM("a", 1.0), true},
			{uItems, []string{"a"}, true},
			{uItems, []string{"a", "b"}, false},
			{uItemsAll, r110wfvL(1.0, 2.0), true},
			{uItemsSchema, r110wfvL(1.0, "a"), true},
			{uItemsSchema, r110wfvL(1.0, 2.0), false},
		},
		"sem/format-annotation": {
			{email, "not-an-email", true},
			{email, "a@b.co", true},
			{email, 1.0, false},
			{r110wfvM("format", "date-time"), "x", true},
			{r110wfvM("format", "uuid"), "x", true},
			{r110wfvM("format", "ipv4"), "999", true},
			{r110wfvM("format", "uri"), "::", true},
			{r110wfvM("format", "email"), 1.0, true},
			{r110wfvM("type", "string", "format", "email", "minLength", 3), "ab", false},
		},
		// Ajv: "integer" is Number.isInteger (1e300 is one); strict: false
		// keeps NaN a number; multipleOf compares data/m with parseInt.
		"sem/number-js": {
			{r110wfvM("type", "integer"), 1e300, true},
			{r110wfvM("type", "integer"), 1.5, false},
			{r110wfvM("type", "integer"), 4.0, true},
			{r110wfvM("type", "integer"), math.Copysign(0, -1), true},
			{r110wfvM("type", "integer"), float64(1 << 53), true},
			// NaN cannot be encoded (encoding/json), so it is never sent:
			// an issue (r111wfv, round-110 ruling 2), not a JS number.
			{r110wfvM("type", "number"), math.NaN(), false},
			{r110wfvM("multipleOf", 0.5), math.NaN(), false},
			{r110wfvM("multipleOf", 1), 1e21, false},
			{r110wfvM("multipleOf", 0.1), 0.3, false},
			{r110wfvM("multipleOf", 0.5), 2.5, true},
		},
		// Ajv uniqueItems with an items schema of scalar types skips the
		// items of a wrong type (items reports them): the verdict is the
		// items verdict, and TestR110wfvUniqueItemsTypedFastPath checks
		// that no duplicate issue is added for them.
		"sem/uniqueItems-typed": {
			{r110wfvUniq, r110wfvL(nil, nil), false},
			{r110wfvUniq, r110wfvL("a", "a"), false},
			{r110wfvUniq, r110wfvL("a", "b"), true},
			{r110wfvUniq, r110wfvL(), true},
			{r110wfvUniq, r110wfvL(1.0, 1.0), false},
			{r110wfvUniq, []string{"a", "a"}, false},
			{r110wfvUniq, []string{"a", "b"}, true},
			{r110wfvM("uniqueItems", true), r110wfvL(r110wfvM("a", 1.0), r110wfvM("a", 1.0)), false},
			{r110wfvM("uniqueItems", true), r110wfvL(r110wfvM("a", 1.0), r110wfvM("a", 2.0)), true},
		},
		"sem/properties-typed-map": {
			{typedProps, r110wfvM("x", "a"), true},
			{typedProps, r110wfvM("x", 1.0), false},
			{typedProps, r110wfvM(), true},
			{typedProps, 1.0, false},
			{typedProps, r110wfvM("y", 1.0), true},
			{typedProps, r110wfvSemS{X: 1}, false},
			{typedProps, &r110wfvSemS{X: "a"}, true},
			{typedProps, map[string]int{"x": 1}, false},
		},
	}
}

func TestR110wfvSemantics(t *testing.T) {
	ids := r110wfvSemanticsIDs()
	for id, cases := range ids {
		if len(cases) < 8 {
			t.Errorf("%s: %d cases, want at least 8", id, len(cases))
		}
		for i, c := range cases {
			got := r110wfvValidate(c.schema, c.value)
			if (got == "") != c.valid {
				t.Errorf("%s case %d (%v against %v): got %q, want valid=%v", id, i, c.value, c.schema, got, c.valid)
			}
		}
	}
	// Adversarial values under each keyword: a verdict, never a crash or a hang.
	adv := []interface{}{math.NaN(), math.Inf(1), func() {}, make(chan int), (*int)(nil), map[string]interface{}(nil), r110wfvUnhashable{V: map[string]interface{}{}}, [1]interface{}{[]interface{}{1}}}
	for id, cases := range ids {
		for _, c := range cases[:1] {
			for j, v := range adv {
				for _, in := range []interface{}{v, r110wfvM("x", v), r110wfvL(v)} {
					if got := r110wfvValidate(c.schema, in); len(got) > 6 && (got[:6] == "panic:" || got[:5] == "hang:") {
						t.Errorf("%s adversarial %d (%s): %s", id, j, fmt.Sprintf("%T", v), got)
					}
				}
			}
		}
	}
}

var r110wfvUniq = r110wfvM("type", "array", "items", r110wfvM("type", "string"), "uniqueItems", true)

func TestR110wfvUniqueItemsTypedFastPath(t *testing.T) {
	cases := []struct {
		in  interface{}
		dup bool
	}{
		{r110wfvL(nil, nil), false},
		{r110wfvL(1.0, 1.0), false},
		{r110wfvL(r110wfvM(), r110wfvM()), false},
		{r110wfvL("a", "a"), true},
		{r110wfvL("a", 1.0, "a"), true},
		{r110wfvL(nil, "b", nil, "b"), true},
		{[]string{"x", "x"}, true},
		{r110wfvL(true, true, "c"), false},
	}
	for i, c := range cases {
		got := r110wfvValidate(r110wfvUniq, c.in)
		if strings.Contains(got, "duplicate items") != c.dup {
			t.Errorf("case %d: %q, want a duplicate issue: %v", i, got, c.dup)
		}
	}
}

// r110wfvSemIDs is r110wfvSemanticsIDs, built once for the matrix.
var r110wfvSemIDs = r110wfvSemanticsIDs()
