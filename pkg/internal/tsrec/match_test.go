package tsrec

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
)

func asrt(matcher string, received interface{}, expected ...interface{}) tsfixture.RecAssertion {
	return tsfixture.RecAssertion{Matcher: matcher, Received: received, Expected: expected}
}

func j(m map[string]interface{}) map[string]interface{} { return m }

func TestCheckMatchers(t *testing.T) {
	und := j(map[string]interface{}{"$undefined": true})
	cases := []struct {
		name string
		a    tsfixture.RecAssertion
		got  Got
		want string // "", "mismatch" or "unsupported"
	}{
		{"toBe string ok", asrt("toBe", "a", "a"), Got{Value: "a"}, ""},
		{"toBe string wrong", asrt("toBe", "a", "a"), Got{Value: "b"}, "mismatch"},
		{"toBe object is unsupported", asrt("toBe", j(nil), j(nil)), Got{Value: map[string]interface{}{}}, "unsupported"},
		{"toEqual nested ok", asrt("toEqual", nil, map[string]interface{}{"a": []interface{}{1.0, "x"}}), Got{Value: map[string]interface{}{"a": []interface{}{1.0, "x"}}}, ""},
		{"toEqual ignores undefined props", asrt("toEqual", nil, map[string]interface{}{"a": 1.0, "b": und}), Got{Value: map[string]interface{}{"a": 1.0}}, ""},
		{"toEqual extra go key fails", asrt("toEqual", nil, map[string]interface{}{"a": 1.0}), Got{Value: map[string]interface{}{"a": 1.0, "c": 2.0}}, "mismatch"},
		{"toEqual wrong number", asrt("toEqual", nil, 2.0), Got{Value: 3.0}, "mismatch"},
		{"toEqual bytes", asrt("toEqual", nil, j(map[string]interface{}{"$bytes": "AQI="})), Got{Value: []byte{1, 2}}, ""},
		{"toEqual bytes wrong", asrt("toEqual", nil, j(map[string]interface{}{"$bytes": "AQI="})), Got{Value: []byte{1, 3}}, "mismatch"},
		{"objectContaining ok", asrt("toEqual", nil, j(map[string]interface{}{"$asym": "ObjectContaining", "sample": map[string]interface{}{"a": 1.0}})), Got{Value: map[string]interface{}{"a": 1.0, "z": 9.0}}, ""},
		{"objectContaining miss", asrt("toEqual", nil, j(map[string]interface{}{"$asym": "ObjectContaining", "sample": map[string]interface{}{"a": 1.0}})), Got{Value: map[string]interface{}{"a": 2.0}}, "mismatch"},
		{"any(String)", asrt("toEqual", nil, j(map[string]interface{}{"$asym": "Any", "cls": "String"})), Got{Value: "x"}, ""},
		{"toBeUndefined missing", asrt("toBeUndefined", und), Got{Value: Undefined{}}, ""},
		{"toBeUndefined null fails", asrt("toBeUndefined", und), Got{Value: nil}, "mismatch"},
		{"toContain substring", asrt("toContain", "", "ell"), Got{Value: "hello"}, ""},
		{"toContain array", asrt("toContain", nil, "b"), Got{Value: []interface{}{"a", "b"}}, ""},
		{"toHaveLength", asrt("toHaveLength", nil, 2.0), Got{Value: []interface{}{1.0, 2.0}}, ""},
		{"toMatchObject subset", asrt("toMatchObject", nil, map[string]interface{}{"a": map[string]interface{}{"b": 1.0}}), Got{Value: map[string]interface{}{"a": map[string]interface{}{"b": 1.0, "c": 2.0}}}, ""},
		{"toMatch regexp", asrt("toMatch", "", j(map[string]interface{}{"$regexp": map[string]interface{}{"source": "^a+$", "flags": ""}})), Got{Value: "aaa"}, ""},
		{"toHaveProperty path value", asrt("toHaveProperty", nil, "a.b", 1.0), Got{Value: map[string]interface{}{"a": map[string]interface{}{"b": 1.0}}}, ""},
		{"toThrow message", asrt("toThrow", nil, "bad input"), Got{Err: errors.New("bad input here")}, ""},
		{"toThrow wrong message", asrt("toThrow", nil, "other"), Got{Err: errors.New("bad input here")}, "mismatch"},
		{"toThrow nothing thrown", asrt("toThrow", nil), Got{Value: 1.0}, "mismatch"},
		{"toThrow class unsupported", asrt("toThrow", nil, j(map[string]interface{}{"$fn": true, "name": "TypeError"})), Got{Err: errors.New("x")}, "unsupported"},
		{"unknown matcher fails", asrt("toBeWhatever", nil), Got{Value: 1.0}, "unsupported"},
		{"spy matcher fails", tsfixture.RecAssertion{Matcher: "toHaveBeenCalled", Spy: true}, Got{}, "unsupported"},
		{"inline snapshot equals TS value", asrt("toMatchInlineSnapshot", map[string]interface{}{"a": 1.0}, "..."), Got{Value: map[string]interface{}{"a": 1.0}}, ""},
		{"inline snapshot wrong value", asrt("toMatchInlineSnapshot", map[string]interface{}{"a": 1.0}, "..."), Got{Value: map[string]interface{}{"a": 2.0}}, "mismatch"},
		{"go error on value matcher", asrt("toBe", "a", "a"), Got{Err: errors.New("boom")}, "mismatch"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Check(c.a, c.got)
			switch c.want {
			case "":
				if err != nil {
					t.Fatalf("want pass, got %v", err)
				}
			case "mismatch":
				var m *Mismatch
				if !errors.As(err, &m) {
					t.Fatalf("want mismatch, got %v", err)
				}
			case "unsupported":
				if !IsUnsupported(err) {
					t.Fatalf("want unsupported, got %v", err)
				}
			}
		})
	}
}

func TestCheckNotModifier(t *testing.T) {
	a := asrt("toBe", "a", "a")
	a.Mods = []string{"not"}
	if err := Check(a, Got{Value: "b"}); err != nil {
		t.Fatalf("not.toBe on different values should pass: %v", err)
	}
	if err := Check(a, Got{Value: "a"}); err == nil {
		t.Fatal("not.toBe on equal values must fail")
	}
}

// A wrong expected value makes the runner fail: the negative fixture of the
// pure-function replay.
func TestReplayPureNegativeFixture(t *testing.T) {
	good := tsfixture.WireTest{
		Key: "k1", Complete: true, Test: "adds",
		FnCalls:    []tsfixture.FnCall{{Fn: "add", Args: []interface{}{1.0, 2.0}, Result: 3.0}},
		Assertions: []tsfixture.RecAssertion{{I: 0, Matcher: "toBe", Received: 3.0, Expected: []interface{}{3.0}, LastCall: 0}},
	}
	add := map[string]PureFn{"add": func(a []interface{}) (interface{}, error) { return a[0].(float64) + a[1].(float64), nil }}
	bad := good
	bad.Key = "k2"
	bad.Assertions = []tsfixture.RecAssertion{{I: 0, Matcher: "toBe", Received: 3.0, Expected: []interface{}{4.0}, LastCall: 0}}
	unknown := good
	unknown.Key = "k3"
	unknown.FnCalls = []tsfixture.FnCall{{Fn: "sub", Args: []interface{}{1.0, 2.0}, Result: 3.0}}
	partial := good
	partial.Key = "k4"
	partial.Complete = false
	partial.Partial = []string{"timer-use"}

	got, errs := PureResults("f", []tsfixture.WireTest{good, bad, unknown, partial}, add)
	if len(errs) != 1 {
		t.Fatalf("want 1 engine error (unknown operation; assertion failures are judged by CheckKnown), got %v", errs)
	}
	state := map[string]string{}
	for _, r := range got {
		state[r.Key] = r.State
	}
	for _, r := range got {
		if r.Key == "k2" && len(r.Failures) != 1 {
			t.Errorf("k2 must carry its failure for the known-failures check: %+v", r)
		}
	}
	want := map[string]string{"k1": StateProved, "k2": StateFailed, "k3": StateFailed, "k4": StatePartial}
	for k, w := range want {
		if state[k] != w {
			t.Errorf("%s: state %q, want %q (%v)", k, state[k], w, got)
		}
	}
}
