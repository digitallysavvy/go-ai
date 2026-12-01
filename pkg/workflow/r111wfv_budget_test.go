package workflow

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

func r111wfvSchemaOf(s string) map[string]interface{} { return r110wfvJS(s)() }

// TestR111wfvBudgetsKeepLegitimateInputs: the step budget, the per-value run
// cap and the depth cap never reject a legitimate input; each row has a valid
// and an invalid variant, and the invalid one names the bad value.
func TestR111wfvBudgetsKeepLegitimateInputs(t *testing.T) {
	branches := make([]string, 100)
	for i := range branches {
		branches[i] = fmt.Sprintf(`{"const":%d}`, i)
	}
	allOf := `{"type":"integer"}`
	for i := 0; i < 50; i++ {
		allOf = fmt.Sprintf(`{"allOf":[%s,{"minimum":0}]}`, allOf)
	}
	objs := func(n int, bad bool) interface{} {
		s := make([]interface{}, n)
		for i := range s {
			m := map[string]interface{}{}
			for j := 0; j < 10; j++ {
				m[fmt.Sprintf("p%d", j)] = float64(j)
			}
			s[i] = m
		}
		if bad {
			s[n-1].(map[string]interface{})["p9"] = "x"
		}
		return s
	}
	ints := func(n, mod int, bad bool) interface{} {
		s := make([]interface{}, n)
		for i := range s {
			s[i] = float64(i % mod)
		}
		if bad {
			s[n-1] = -1.0
		}
		return s
	}
	rows := []struct {
		name    string
		sch     map[string]interface{}
		in      func(bad bool) interface{}
		badPath string
		// perValue is the most subschema applications one value of the row
		// needs, read off the schema (anyOf: the anyOf node and its 100
		// branches; allOf-chain-50: 50 allOf nodes, 50 minimum branches and
		// the type; recursive: two per level): the walk must stay linear.
		perValue int
	}{
		{"1e6-scalars", r111wfvSchemaOf(`{"type":"array","items":{"type":"number","minimum":0}}`), func(bad bool) interface{} { return ints(1000000, 7, bad) }, "data/999999", 1},
		{"1e5-objects-x10", r111wfvSchemaOf(`{"type":"array","items":{"type":"object","additionalProperties":{"type":"number"}}}`), func(bad bool) interface{} { return objs(100000, bad) }, "data/99999/p9", 1},
		{"9999-deep-recursive", r110wfvRecursive(), func(bad bool) interface{} {
			if bad {
				return r110wfvNest(9998, 5.0)
			}
			return r110wfvNest(9998, map[string]interface{}{})
		}, "data" + strings.Repeat("/x", 9998), 2},
		{"anyOf-100-over-1e4", r111wfvSchemaOf(`{"type":"array","items":{"anyOf":[` + strings.Join(branches, ",") + `]}}`), func(bad bool) interface{} { return ints(10000, 100, bad) }, "data/9999", 101},
		{"oneOf-overlapping", r111wfvSchemaOf(`{"type":"array","items":{"oneOf":[{"type":"integer","minimum":0},{"type":"integer","maximum":-1},{"type":"string"}]}}`), func(bad bool) interface{} {
			s := ints(10000, 50, false).([]interface{})
			if bad {
				s[9999] = 1.5 // matches none
			}
			return s
		}, "data/9999", 4},
		{"allOf-chain-50", r111wfvSchemaOf(`{"type":"array","items":` + allOf + `}`), func(bad bool) interface{} { return ints(10000, 9, bad) }, "data/9999", 101},
	}
	for _, r := range rows {
		for _, bad := range []bool{false, true} {
			in := r.in(bad)
			_, values, err := ajvInputView(in)
			if err != nil {
				t.Fatalf("%s: input view: %v", r.name, err)
			}
			// The step count is the work bound, deterministic on any machine
			// (CI run 46525042743: the former 20 s wall-clock bound failed under
			// -race on a loaded runner, 26 to 33 s, with the same walk).
			got, steps, _, _, d := r111wfvmemoSteps(r.sch, in)
			if got != "" {
				got = r110wfvPrefix + got
			}
			switch {
			case strings.Contains(got, "too complex") || strings.Contains(got, "nested more than"):
				t.Errorf("%s bad=%v: a backstop rejected a legitimate input: %.200s", r.name, bad, got)
			case !bad && got != "":
				t.Errorf("%s: valid input rejected: %.200s", r.name, got)
			case bad && !strings.Contains(got, r.badPath+" "):
				t.Errorf("%s: invalid input: %.300s, want an issue at %.60s", r.name, got, r.badPath)
			}
			if steps > r.perValue*values+1 {
				t.Errorf("%s bad=%v: %d steps for %d values, want at most %d per value", r.name, bad, steps, values, r.perValue)
			}
			t.Logf("%s bad=%v: %d steps for %d values in %v", r.name, bad, steps, values, d)
		}
	}
}

// TestR111wfvDataEdgeDoublingIsBounded moved to r111wfvmemo_test.go as
// TestR111wfvmemoDataDoublingLinear: the memo makes that schema linear (it
// was ended only by the per-call budget, as "too complex").

type r111wfvCountingMarshaler struct{ n *int32 }

func (m r111wfvCountingMarshaler) MarshalJSON() ([]byte, error) {
	if atomic.AddInt32(m.n, 1)%2 == 1 {
		return []byte(`"ok"`), nil
	}
	return []byte(`5`), nil
}

// TestR111wfvMarshalerCalledOnce: the validator runs a caller's MarshalJSON
// once per call (the view), so it validates exactly one output; a marshaler
// whose output changes between calls is validated on the first, and what a
// later encoding of the returned value sends is the caller's (the function
// returns the defaulted input, not its view; the engine itself never calls
// ValidateSerializableToolInput).
func TestR111wfvMarshalerCalledOnce(t *testing.T) {
	var n int32
	sch := r111wfvSchemaOf(`{"type":"object","properties":{"m":{"type":"string"}}}`)
	in := map[string]interface{}{"m": r111wfvCountingMarshaler{&n}}
	if got := r110wfvValidate(r111wfvSchemaOf(`{"type":"object","additionalProperties":{"type":"string"}}`), in); got != "" {
		t.Fatalf("first output \"ok\": %q", got)
	}
	if c := atomic.LoadInt32(&n); c != 1 {
		t.Fatalf("MarshalJSON called %d times in one validation", c)
	}
	_ = sch
}

// TestR111wfvErrorOutput: issue paths escape "/" and "~" and keep dots, empty
// and unicode keys; the issue order is the same on every run (map iteration);
// a 5 MB value is never echoed into the message.
func TestR111wfvErrorOutput(t *testing.T) {
	sch := r111wfvSchemaOf(`{"type":"object","additionalProperties":{"type":"string"}}`)
	in := map[string]interface{}{"a/b": 1, "t~x": 1, "a.b": 1, "": 1, "ключ": 1, "ok": "s", "z": 1, "m": 1}
	first := r110wfvValidate(sch, in)
	for _, p := range []string{"data/a~1b must be string", "data/t~0x must be string", "data/a.b must be string", "data/ must be string", "data/ключ must be string"} {
		if !strings.Contains(first, p) {
			t.Errorf("missing %q in %q", p, first)
		}
	}
	for i := 0; i < 100; i++ {
		if got := r110wfvValidate(sch, in); got != first {
			t.Fatalf("run %d: %q, first %q", i, got, first)
		}
	}
	big := strings.Repeat("x", 5<<20)
	for _, s := range []string{
		`{"type":"number"}`, `{"enum":["a","b"]}`, `{"const":"a"}`, `{"maxLength":3}`, `{"pattern":"^a"}`,
		`{"type":"array","uniqueItems":true}`, `{"not":{"type":"string"}}`, `{"anyOf":[{"type":"number"},{"maxLength":1}]}`,
	} {
		for _, v := range []interface{}{big, []interface{}{big, big}, map[string]interface{}{"k": big}} {
			got := r110wfvValidate(r111wfvSchemaOf(s), v)
			if len(got) > 4096 {
				t.Errorf("schema %s: message of %d bytes", s, len(got))
			}
		}
	}
}

// TestR111wfvIssueTextBounded: data nested n levels deep under a recursive
// schema that fails at every level gave n issues of up to n path segments
// (b76bcba2e: 100 MB of text for a 9990-level input; new with round 110's
// deep-data fix, as the 64-hop cap had stopped the walk before): the text
// keeps the leading issues within 1 MiB and counts the rest. A short list is
// unchanged.
func TestR111wfvIssueTextBounded(t *testing.T) {
	sch := r111wfvSchemaOf(`{"$defs":{"n":{"type":"object","properties":{"x":{"$ref":"#/$defs/n"}},"required":["y"]}},"$ref":"#/$defs/n"}`)
	_, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t", Parameters: sch}, r110wfvNest(9990, map[string]interface{}{}))
	got := strings.TrimPrefix(fmt.Sprint(err), r110wfvPrefix)
	if len(got) > ajvMaxIssueBytes+100 || !strings.HasPrefix(got, "data is missing required property \"y\", data/x is missing") || !strings.HasSuffix(got, " more issues") {
		t.Fatalf("deep failing input: %d bytes, starts %.80q, ends %q", len(got), got, got[max(0, len(got)-40):])
	}
	short := r110wfvValidate(sch, r110wfvNest(2, map[string]interface{}{}))
	if short != `data is missing required property "y", data/x is missing required property "y", data/x/x is missing required property "y"` {
		t.Fatalf("short list: %q", short)
	}
}
