package workflow

import (
	"fmt"
	"strings"
	"testing"
)

// r111wfvmemoLegitRow is one row of the legitimate-input table (the rows of
// TestR111wfvBudgetsKeepLegitimateInputs), for the memo's before / after
// benchmarks.
type r111wfvmemoLegitRow struct {
	name string
	sch  map[string]interface{}
	in   func(bad bool) interface{}
}

func r111wfvmemoLegitRows() []r111wfvmemoLegitRow {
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
	return []r111wfvmemoLegitRow{
		{"1e6-scalars", r111wfvSchemaOf(`{"type":"array","items":{"type":"number","minimum":0}}`), func(bad bool) interface{} { return ints(1000000, 7, bad) }},
		{"1e5-objects-x10", r111wfvSchemaOf(`{"type":"array","items":{"type":"object","additionalProperties":{"type":"number"}}}`), func(bad bool) interface{} { return objs(100000, bad) }},
		{"9999-deep-recursive", r110wfvRecursive(), func(bad bool) interface{} {
			if bad {
				return r110wfvNest(9998, 5.0)
			}
			return r110wfvNest(9998, map[string]interface{}{})
		}},
		{"anyOf-100-over-1e4", r111wfvSchemaOf(`{"type":"array","items":{"anyOf":[` + strings.Join(branches, ",") + `]}}`), func(bad bool) interface{} { return ints(10000, 100, bad) }},
		{"oneOf-overlapping", r111wfvSchemaOf(`{"type":"array","items":{"oneOf":[{"type":"integer","minimum":0},{"type":"integer","maximum":-1},{"type":"string"}]}}`), func(bad bool) interface{} {
			s := ints(10000, 50, false).([]interface{})
			if bad {
				s[9999] = 1.5
			}
			return s
		}},
		{"allOf-chain-50", r111wfvSchemaOf(`{"type":"array","items":` + allOf + `}`), func(bad bool) interface{} { return ints(10000, 9, bad) }},
	}
}

// BenchmarkR111wfvmemoLegit times the legitimate-input table (run with
// -benchtime=1x -count=n; one op is one whole validation).
func BenchmarkR111wfvmemoLegit(b *testing.B) {
	for _, r := range r111wfvmemoLegitRows() {
		for _, bad := range []bool{false, true} {
			r, bad := r, bad
			b.Run(fmt.Sprintf("%s/bad=%v", r.name, bad), func(b *testing.B) {
				def := SerializableToolDef{Name: "t", Parameters: r.sch}
				in := r.in(bad)
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					_, err := ValidateSerializableToolInput(def, in)
					if (err != nil) != bad {
						b.Fatalf("bad=%v: %v", bad, err)
					}
				}
			})
		}
	}
}
