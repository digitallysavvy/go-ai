package workflow

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
		limit   time.Duration
	}{
		{"1e6-scalars", r111wfvSchemaOf(`{"type":"array","items":{"type":"number","minimum":0}}`), func(bad bool) interface{} { return ints(1000000, 7, bad) }, "data/999999", 20 * time.Second},
		{"1e5-objects-x10", r111wfvSchemaOf(`{"type":"array","items":{"type":"object","additionalProperties":{"type":"number"}}}`), func(bad bool) interface{} { return objs(100000, bad) }, "data/99999/p9", 20 * time.Second},
		{"9999-deep-recursive", r110wfvRecursive(), func(bad bool) interface{} {
			if bad {
				return r110wfvNest(9998, 5.0)
			}
			return r110wfvNest(9998, map[string]interface{}{})
		}, "data" + strings.Repeat("/x", 9998), 20 * time.Second},
		{"anyOf-100-over-1e4", r111wfvSchemaOf(`{"type":"array","items":{"anyOf":[` + strings.Join(branches, ",") + `]}}`), func(bad bool) interface{} { return ints(10000, 100, bad) }, "data/9999", 20 * time.Second},
		{"oneOf-overlapping", r111wfvSchemaOf(`{"type":"array","items":{"oneOf":[{"type":"integer","minimum":0},{"type":"integer","maximum":-1},{"type":"string"}]}}`), func(bad bool) interface{} {
			s := ints(10000, 50, false).([]interface{})
			if bad {
				s[9999] = 1.5 // matches none
			}
			return s
		}, "data/9999", 20 * time.Second},
		{"allOf-chain-50", r111wfvSchemaOf(`{"type":"array","items":` + allOf + `}`), func(bad bool) interface{} { return ints(10000, 9, bad) }, "data/9999", 20 * time.Second},
	}
	for _, r := range rows {
		for _, bad := range []bool{false, true} {
			start := time.Now()
			_, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t", Parameters: r.sch}, r.in(bad))
			d := time.Since(start)
			got := ""
			if err != nil {
				got = err.Error()
			}
			switch {
			case strings.Contains(got, "too complex") || strings.Contains(got, "nested more than"):
				t.Errorf("%s bad=%v: a backstop rejected a legitimate input: %.200s", r.name, bad, got)
			case !bad && got != "":
				t.Errorf("%s: valid input rejected: %.200s", r.name, got)
			case bad && !strings.Contains(got, r.badPath+" "):
				t.Errorf("%s: invalid input: %.300s, want an issue at %.60s", r.name, got, r.badPath)
			}
			if d > r.limit {
				t.Errorf("%s bad=%v: took %v", r.name, bad, d)
			}
			t.Logf("%s bad=%v: %v", r.name, bad, d)
		}
	}
}

// TestR111wfvDataEdgeDoublingIsBounded: a schema DAG that doubles across data
// edges (each level applies two subschemas to the same property) visits the
// value at depth d 2^d times in runs of two, so the per-value run cap does
// not apply; the per-call budget (20000 + 200 per value) ends it, in time
// linear in the input. This is the documented limit of the walk; v0.5.2 is
// exponential here too.
func TestR111wfvDataEdgeDoublingIsBounded(t *testing.T) {
	defs := ""
	for i := 0; i < 22; i++ {
		defs += fmt.Sprintf(`"d%d":{"allOf":[{"properties":{"x":{"$ref":"#/$defs/d%d"}}},{"properties":{"x":{"$ref":"#/$defs/d%d"}}}]},`, i, i+1, i+1)
	}
	defs += `"d22":{"type":"string"}`
	sch := r111wfvSchemaOf(`{"$defs":{` + defs + `},"type":"array","items":{"$ref":"#/$defs/d0"}}`)
	var per []time.Duration
	for _, n := range []int{100, 1000} {
		in := make([]interface{}, n)
		for i := range in {
			in[i] = r110wfvNest(22, "s")
		}
		start := time.Now()
		_, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t", Parameters: sch}, in)
		d := time.Since(start)
		got := strings.TrimPrefix(fmt.Sprint(err), r110wfvPrefix)
		per = append(per, d)
		if got != "data is too deeply nested or too complex to validate" {
			t.Errorf("n=%d: %.200q", n, got)
		}
		t.Logf("data-edge doubling, 22 levels, %d elements (%d values): %v", n, n*23+1, d)
	}
	if per[1] > 30*per[0]+time.Second {
		t.Errorf("not linear: %v for 10x the input of %v", per[1], per[0])
	}
}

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
