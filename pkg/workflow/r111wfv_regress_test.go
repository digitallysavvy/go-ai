package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"testing"
	"unsafe"
)

// r111wfvGeneric is the second-oracle verdict for (schema, input): validate
// the generic decoding of the input's JSON encoding.
func r111wfvRef(t *testing.T, sch map[string]interface{}, in interface{}) r110wfvResult {
	t.Helper()
	r, unenc := r111wfvReference(sch, in)
	if unenc {
		return r110wfvResult{class: "invalid", text: "unencodable"}
	}
	return r
}

type r111wfvTextErrKey struct{ A string }

func (r111wfvTextErrKey) MarshalText() ([]byte, error) { return nil, errors.New("r111wfv key failure") }

type r111wfvInvalidJSON struct{}

func (r111wfvInvalidJSON) MarshalJSON() ([]byte, error) { return []byte(`{"a":`), nil }

type r111wfvHolder struct {
	Name string
	V    interface{}
}

// TestR111wfvUnencodableIsAnIssue: a value encoding/json cannot encode is an
// issue naming its path at every position, under an accept-all schema and a
// typed one; never accepted (round-110 ruling 2; at 8486637f4 and b76bcba2e a
// func, a chan, NaN, an unsupported map key... under {} was valid).
func TestR111wfvUnencodableIsAnIssue(t *testing.T) {
	var nf func()
	var nc chan int
	values := []struct {
		name string
		v    interface{}
		typ  string // %T in the issue
	}{
		{"chan", make(chan int), "chan int"},
		{"nil-chan", nc, "chan int"},
		{"func", func() {}, "func()"},
		{"nil-func", nf, "func()"},
		{"unsafe-pointer", unsafe.Pointer(&nf), "unsafe.Pointer"},
		{"complex", complex(1, 2), "complex128"},
		{"nan64", math.NaN(), "float64"},
		{"nan32", float32(math.NaN()), "float32"},
		{"inf", math.Inf(1), "float64"},
		{"neg-inf", math.Inf(-1), "float64"},
		{"bool-key", map[bool]string{true: "a"}, "map[bool]string"},
		{"array-key", map[[2]int]string{{1, 2}: "a"}, "map[[2]int]string"},
		{"text-key-error", map[r111wfvTextErrKey]int{{"a"}: 1}, "map[workflow.r111wfvTextErrKey]int"},
		{"bad-number", json.Number("x"), "json.Number"},
		// json.RawMessage is an alias of jsontext.Value on Go 1.27: %T names the
		// type the running release has.
		{"bad-raw", json.RawMessage(`{"a":`), fmt.Sprintf("%T", json.RawMessage(nil))},
		{"marshal-error", r110wfvErrMarshaler{}, "workflow.r110wfvErrMarshaler"},
		{"invalid-json", r111wfvInvalidJSON{}, "workflow.r111wfvInvalidJSON"},
		{"marshal-panic", r110wfvPanicMarshaler{}, "workflow.r110wfvPanicMarshaler"},
	}
	places := []struct {
		name  string
		place func(v interface{}) interface{}
		path  string
	}{
		{"root", func(v interface{}) interface{} { return v }, "data"},
		{"map", func(v interface{}) interface{} { return map[string]interface{}{"a/b": v} }, "data/a~1b"},
		{"slice", func(v interface{}) interface{} { return []interface{}{1, v} }, "data/1"},
		{"deep", func(v interface{}) interface{} {
			return map[string]interface{}{"x": []interface{}{map[string]interface{}{"y": v}}}
		}, "data/x/0/y"},
		// A struct encodes as a whole: the issue names the struct.
		{"struct", func(v interface{}) interface{} { return map[string]interface{}{"s": r111wfvHolder{Name: "n", V: v}} }, "data/s"},
		{"typed-slice", func(v interface{}) interface{} { return map[string]interface{}{"t": []interface{}{[]interface{}{v}}} }, "data/t/0/0"},
	}
	schemas := map[string]map[string]interface{}{
		"empty":  {},
		"typed":  {"type": []interface{}{"object", "array", "number", "string", "null", "boolean"}},
		"anyOf":  {"anyOf": []interface{}{map[string]interface{}{}, map[string]interface{}{"type": "string"}}},
		"addl":   {"additionalProperties": true, "items": true},
		"defaul": {"type": "object", "properties": map[string]interface{}{"z": map[string]interface{}{"default": 1.0}}},
	}
	for _, v := range values {
		for _, p := range places {
			for sn, sch := range schemas {
				if sn == "defaul" && p.name != "map" && p.name != "deep" && p.name != "struct" {
					continue
				}
				got := r110wfvValidate(sch, p.place(v.v))
				verb := "failed"
				if v.name == "marshal-panic" {
					verb = "panicked"
				}
				typ := v.typ
				if p.name == "struct" {
					typ = "workflow.r111wfvHolder"
				}
				want := fmt.Sprintf("%s must be JSON-encodable (encoding %s %s", p.path, typ, verb)
				if !strings.Contains(got, want) {
					t.Errorf("%s at %s, schema %s: got %q, want an issue %q", v.name, p.name, sn, got, want)
				}
			}
		}
	}
}

// TestR111wfvNumbersAsSent: numbers compare as the doubles the receiver
// reads (Ajv's equal): 1e3 is 1000, -0 is 0, and integers past 2^53 that round
// to the same double are equal. Each verdict equals the second oracle.
func TestR111wfvNumbersAsSent(t *testing.T) {
	big1 := new(big.Int).Lsh(big.NewInt(1), 70)
	cases := []struct {
		name  string
		sch   string
		in    interface{}
		valid bool
	}{
		{"json-number-exp-enum", `{"enum":[1000]}`, json.Number("1e3"), true},
		{"json-number-exp-const", `{"const":{"a":[1000]}}`, map[string]interface{}{"a": []interface{}{json.Number("1e3")}}, true},
		{"neg-zero-const", `{"const":0}`, math.Copysign(0, -1), true},
		{"neg-zero-enum", `{"enum":[0]}`, map[string]interface{}{"x": math.Copysign(0, -1)}["x"], true},
		{"neg-zero-unique", `{"uniqueItems":true}`, []interface{}{0.0, math.Copysign(0, -1)}, false},
		{"neg-zero-unique-typed", `{"items":{"type":"number"},"uniqueItems":true}`, []interface{}{0, math.Copysign(0, -1)}, false},
		{"json-number-unique-typed", `{"items":{"type":"number"},"uniqueItems":true}`, []interface{}{json.Number("1e3"), 1000}, false},
		{"big-int64-const", `{"const":9007199254740992}`, int64(1<<53 + 1), true},
		{"big-int64-unique", `{"uniqueItems":true}`, []interface{}{int64(1<<53 + 1), float64(1 << 53)}, false},
		{"int-vs-float-const", `{"const":5}`, int8(5), true},
		{"big-int-integer", `{"type":"integer"}`, big1, true},
		{"big-int-const", `{"const":1180591620717411303424}`, big1, true},
		{"float-1e3-integer", `{"type":"integer"}`, 1e3, true},
		{"string-tag", `{"type":"object","properties":{"N":{"type":"string"}}}`, struct {
			N int `json:",string"`
		}{5}, true},
	}
	for _, c := range cases {
		sch := r110wfvJS(c.sch)()
		got := r110wfvCurrent(sch, c.in)
		if (got.class == "valid") != c.valid {
			t.Errorf("%s: got %s %q, want valid=%v", c.name, got.class, got.text, c.valid)
		}
		if ref := r111wfvRef(t, sch, c.in); ref.class != got.class {
			t.Errorf("%s: current %s %q, second oracle %s %q", c.name, got.class, got.text, ref.class, ref.text)
		}
	}
}

// TestR111wfvInvalidUTF8AsSent: encoding/json writes each byte of a string or
// key that is not valid UTF-8 as U+FFFD; the validator checks that string,
// and two keys that become one keep the value of the key that sorts last
// (encoding/json writes keys sorted, the decoder keeps the last).
func TestR111wfvInvalidUTF8AsSent(t *testing.T) {
	cases := []struct {
		name  string
		sch   string
		in    interface{}
		valid bool
	}{
		{"const", `{"const":"a�"}`, "a\xff", true},
		{"enum-in-object", `{"properties":{"x":{"enum":["��"]}}}`, map[string]interface{}{"x": "\xff\xfe"}, true},
		{"required-key", `{"required":["a�"]}`, map[string]interface{}{"a\xff": 1}, true},
		{"additional-key", `{"properties":{"a�":{}},"additionalProperties":false}`, map[string]interface{}{"a\xc0": 1}, true},
		{"collapse-last-wins-valid", `{"properties":{"a�":{"type":"string"}},"maxProperties":1}`, map[string]interface{}{"a\xfe": 1, "a\xff": "s"}, true},
		{"collapse-last-wins-invalid", `{"properties":{"a�":{"type":"string"}}}`, map[string]interface{}{"a\xfe": "s", "a\xff": 1}, false},
		{"unique", `{"uniqueItems":true}`, []interface{}{"\xff", "�"}, false},
		{"pattern", `{"pattern":"^�$"}`, "\xff", true},
		{"maxLength", `{"maxLength":2}`, "\xff\xfe", true},
	}
	for _, c := range cases {
		sch := r110wfvJS(c.sch)()
		got := r110wfvCurrent(sch, c.in)
		if (got.class == "valid") != c.valid {
			t.Errorf("%s: got %s %q, want valid=%v", c.name, got.class, got.text, c.valid)
		}
		if ref := r111wfvRef(t, sch, c.in); ref.class != got.class || ref.text != got.text {
			t.Errorf("%s: current %s %q, second oracle %s %q", c.name, got.class, got.text, ref.class, ref.text)
		}
	}
	// The path names the key as sent.
	if got := r110wfvValidate(r110wfvJS(`{"additionalProperties":{"type":"string"}}`)(), map[string]interface{}{"k\xff": 1}); !strings.Contains(got, "data/k� must be string") {
		t.Errorf("path of a coerced key: %q", got)
	}
}

type r111wfvDeepMarshaler struct{ depth int }

func (m r111wfvDeepMarshaler) MarshalJSON() ([]byte, error) {
	return []byte(strings.Repeat("[", m.depth) + strings.Repeat("]", m.depth)), nil
}

// TestR111wfvMarshalerOutputDepth: the nesting limit applies to the input as
// sent: a marshaler's output counts from where it sits (at b76bcba2e a
// 5000-deep output under 6000 levels of data was walked as 11000 levels).
func TestR111wfvMarshalerOutputDepth(t *testing.T) {
	sch := map[string]interface{}{}
	if got := r110wfvValidate(sch, r110wfvNest(6000, r111wfvDeepMarshaler{5000})); !strings.Contains(got, "must not be nested more than 10000 levels deep") {
		t.Errorf("6000 + 5000 levels: %q", got)
	}
	if got := r110wfvValidate(sch, r110wfvNest(3000, r111wfvDeepMarshaler{5000})); got != "" {
		t.Errorf("3000 + 5000 levels: %q, want valid", got)
	}
	// A marshaler output past the encoder's own limit does not encode.
	if got := r110wfvValidate(sch, r111wfvDeepMarshaler{20000}); !strings.Contains(got, "must be JSON-encodable") {
		t.Errorf("20000-deep marshaler output: %q", got)
	}
	// Both agree with the second oracle.
	for _, in := range []interface{}{r110wfvNest(6000, r111wfvDeepMarshaler{5000}), r110wfvNest(3000, r111wfvDeepMarshaler{5000})} {
		got, ref := r110wfvCurrent(sch, in), r111wfvRef(t, sch, in)
		if got.class != ref.class {
			t.Errorf("current %s %q, second oracle %s %q", got.class, got.text, ref.class, ref.text)
		}
	}
}

// TestR111wfvDoublingDAGEndsFast: a schema DAG that doubles at every level
// (24 levels, no loop) applied to each of 100,000 values ends with the one
// "too complex" issue after the same number of steps whatever the input size:
// the per-value run cap ends it at the first value (at b76bcba2e the per-call
// budget, which grows with the input, ended it: 8 s for 100,000 values). The
// bound is the step count, not the wall clock (CI run 46525042743: the former
// 1 s bound failed under -race on a loaded runner, mostly building the view of
// 100,000 values).
func TestR111wfvDoublingDAGEndsFast(t *testing.T) {
	sch := r110wfvJS(r110wfvDoubling(24))()
	sch = map[string]interface{}{"$defs": sch["$defs"], "type": "array", "items": map[string]interface{}{"$ref": "#/$defs/d0"}}
	first := -1
	for _, n := range []int{1, 1000, 100000} {
		in := make([]interface{}, n)
		got, steps, _, _, d := r111wfvmemoSteps(sch, in)
		t.Logf("n=%d: %d steps in %v", n, steps, d)
		if got != "data is too deeply nested or too complex to validate" {
			t.Errorf("n=%d: %q", n, got)
		}
		if steps > ajvRunSteps+2 {
			t.Errorf("n=%d: %d steps, want the per-value run cap (%d) to end the walk at the first value", n, steps, ajvRunSteps)
		}
		if first < 0 {
			first = steps
		} else if steps != first {
			t.Errorf("n=%d: %d steps, n=1 took %d: the walk grows with the input", n, steps, first)
		}
	}
}

// TestR111wfvResolvedValidatorUnencodable: the validator ResolveSerializableTools
// installs (Tool.ValidateInput) reaches the same issue for an unencodable
// input (jsonValueOf hands the value through when it does not encode).
func TestR111wfvResolvedValidatorUnencodable(t *testing.T) {
	tools := ResolveSerializableTools(map[string]SerializableToolDef{"t": {Name: "t", Type: "function", Parameters: map[string]interface{}{}}})
	for _, in := range []interface{}{
		map[string]interface{}{"f": func() {}},
		map[string]interface{}{"n": math.NaN()},
		map[string]interface{}{"c": make(chan int)},
		map[string]interface{}{"m": map[bool]int{true: 1}},
	} {
		if _, err := tools[0].ValidateInput(in); err == nil || !strings.Contains(err.Error(), "must be JSON-encodable") {
			t.Errorf("%T in a map: %v", in, err)
		}
	}
}
