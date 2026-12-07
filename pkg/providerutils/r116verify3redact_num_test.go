package providerutils_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type (
	v3NamedInt   int32
	v3NamedFloat float64
	v3NamedStr   string
	v3ValNum     struct{ s string }
	v3PtrNum     struct{ s string }
)

func (m v3ValNum) MarshalJSON() ([]byte, error)  { return []byte(m.s), nil }
func (m *v3PtrNum) MarshalJSON() ([]byte, error) { return []byte(m.s), nil }

func v3p[T any](v T) *T { return &v }

type v3Spell struct {
	name string
	v    any
}

// numeric spellings of one JSON number text, plus the values JSON cannot hold
func v3Spellings(text string, f float64, isInt bool, i int64) []v3Spell {
	out := []v3Spell{
		{"float64", f}, {"*float64", v3p(f)}, {"float32", float32(f)}, {"namedFloat", v3NamedFloat(f)},
		{"json.Number", json.Number(text)}, {"*json.Number", v3p(json.Number(text))},
		{"valMarshaler", v3ValNum{text}}, {"ptrMarshaler", &v3PtrNum{text}},
		{"string", text}, {"namedString", v3NamedStr(text)},
		{"any(float64)", any(f)}, {"**float64", v3p(v3p(f))},
	}
	if isInt {
		out = append(out, v3Spell{"int", int(i)}, v3Spell{"int64", i}, v3Spell{"*int", v3p(int(i))},
			v3Spell{"namedInt", v3NamedInt(i)}, v3Spell{"int32", int32(i)})
		if i >= 0 {
			out = append(out, v3Spell{"uint64", uint64(i)}, v3Spell{"uint8", uint8(i)})
		}
	}
	return out
}

type v3Check struct {
	name  string
	check providerutils.OptionCheck
	// the reference: the JSON number the TS (zod) schema would see accepts it
	ok func(f float64) bool
}

func v3Checks() []v3Check {
	lo, hi := 2, 100
	return []v3Check{
		{"OptNumber", providerutils.OptNumber, func(f float64) bool { return true }},
		{"OptInt", providerutils.OptInt(nil, nil), func(f float64) bool { return f == math.Trunc(f) && math.Abs(f) <= 1<<53-1 }},
		{"OptInt[2,100]", providerutils.OptInt(&lo, &hi), func(f float64) bool {
			return f == math.Trunc(f) && math.Abs(f) <= 1<<53-1 && f >= 2 && f <= 100
		}},
		{"OptPositive", providerutils.OptPositive(false), func(f float64) bool { return f > 0 }},
		{"OptPositive(int)", providerutils.OptPositive(true), func(f float64) bool { return f == math.Trunc(f) && f >= 1 && f <= 1<<53-1 }},
		{"OptRange[0.5,1]", providerutils.OptRange(0.5, 1), func(f float64) bool { return f >= 0.5 && f <= 1 }},
		{"OptNumberLiterals", providerutils.OptNumberLiterals(0, 1, 2.5), func(f float64) bool { return f == 0 || f == 1 || f == 2.5 }},
		{"OptBoolOrNumber", providerutils.OptBoolOrNumber, func(f float64) bool { return true }},
	}
}

// Reference model (independent of the checks): a value is the JSON number its
// encoding/json text says; a string, bool, null or object is not a number (zod
// rejects "5" for z.number()); a value JSON cannot hold (NaN, Inf, an invalid
// literal) is rejected. For every numeric spelling x check, ParseProviderOptions
// agrees with the reference; the cells where a spelling is a number that the
// reference accepts and the call rejects (v0.5.3 sent it) are defects, and the
// reverse (a string or a non-integer accepted) are defects.
func TestR116v3NumberViewDifferential(t *testing.T) {
	type num struct {
		text  string
		f     float64
		isInt bool
		i     int64
	}
	nums := []num{
		{"0", 0, true, 0}, {"1", 1, true, 1}, {"2", 2, true, 2}, {"3", 3, true, 3}, {"100", 100, true, 100}, {"101", 101, true, 101},
		{"1.5", 1.5, false, 0}, {"2.5", 2.5, false, 0}, {"0.5", 0.5, false, 0}, {"0.3", 0.3, false, 0}, {"-1", -1, true, -1}, {"-0.5", -0.5, false, 0},
		{"1e2", 100, false, 0}, {"1E2", 100, false, 0}, {"2.0", 2, false, 0}, {"1e0", 1, false, 0},
		{"9007199254740991", 9007199254740991, true, 9007199254740991}, {"9007199254740992", 9007199254740992, true, 9007199254740992},
		{"9007199254740993", 9007199254740993, true, 9007199254740993}, {"9223372036854775807", 9223372036854775807, true, 9223372036854775807},
		{"-9007199254740991", -9007199254740991, true, -9007199254740991}, {"1e21", 1e21, false, 0}, {"5e-324", 5e-324, false, 0},
		{"-0", math.Copysign(0, -1), false, 0},
	}
	var cells, bad int
	report := func(format string, a ...any) {
		bad++
		if bad < 40 {
			t.Errorf(format, a...)
		}
	}
	for _, c := range v3Checks() {
		schema := providerutils.OptionSchema{"n": c.check}
		for _, n := range nums {
			for _, sp := range v3Spellings(n.text, n.f, n.isInt, n.i) {
				cells++
				_, err := providerutils.ParseProviderOptions("p", map[string]any{"p": map[string]any{"n": sp.v}}, schema)
				// reference
				b, merr := json.Marshal(sp.v)
				want := false
				if merr == nil {
					var dec any
					if json.Unmarshal(b, &dec) == nil {
						if f, isNum := dec.(float64); isNum {
							want = c.ok(f)
						} else if _, isBool := dec.(bool); isBool && c.name == "OptBoolOrNumber" {
							want = true
						}
					}
				}
				if (err == nil) != want {
					report("%s %s %q (%s): accepted=%v, reference %v (json %s)", c.name, sp.name, n.text, b, err == nil, want, b)
				}
			}
		}
		for _, sp := range []v3Spell{
			{"NaN", math.NaN()}, {"+Inf", math.Inf(1)}, {"-Inf", math.Inf(-1)}, {"float32 NaN", float32(math.NaN())},
			{"json.Number(abc)", json.Number("abc")}, {"json.Number(01)", json.Number("01")},
			{"true", true}, {"*bool", v3p(true)}, {"null", nil}, {"nil *int", (*int)(nil)}, {"nil *float64", (*float64)(nil)},
			{"[]int", []int{1}}, {"map", map[string]any{"a": 1}}, {"complex", complex(1, 2)}, {"valMarshaler string", v3ValNum{`"5"`}},
			{"valMarshaler null", v3ValNum{`null`}}, {"func", func() {}}, {"chan", make(chan int)},
		} {
			cells++
			_, err := providerutils.ParseProviderOptions("p", map[string]any{"p": map[string]any{"n": sp.v}}, schema)
			want := false
			if c.name == "OptBoolOrNumber" && strings.HasPrefix(sp.name, "true") || sp.name == "*bool" && c.name == "OptBoolOrNumber" {
				want = true
			}
			// a nil pointer / func / chan member is an absent option (omitted)
			switch sp.name {
			case "nil *int", "nil *float64", "func", "chan":
				want = true
			}
			if (err == nil) != want {
				report("%s %s: accepted=%v, reference %v", c.name, sp.name, err == nil, want)
			}
		}
	}
	t.Logf("cells %d, disagreements %d", cells, bad)
}

// A member that cannot be encoded (NaN) does not change how its siblings are
// checked: json.Number("5") beside it is still the number 5.
func TestR116v3NumberViewWithUnencodableSibling(t *testing.T) {
	schema := providerutils.OptionSchema{"n": providerutils.OptNumber, "i": providerutils.OptInt(nil, nil)}
	po := map[string]any{"p": map[string]any{"n": json.Number("5"), "i": v3p(3), "zz": math.NaN()}}
	if _, err := providerutils.ParseProviderOptions("p", po, schema); err != nil {
		t.Errorf("valid members rejected beside a NaN member: %v", err)
	}
	po = map[string]any{"p": map[string]any{"n": math.NaN(), "i": 1.5}}
	if _, err := providerutils.ParseProviderOptions("p", po, schema); err == nil {
		t.Error("NaN and 1.5 accepted")
	}
}
