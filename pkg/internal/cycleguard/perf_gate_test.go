package cycleguard

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

// The inputs are the ones of the round-106 benchmarks (r106core_bench_test.go).

func perfProps(n int) map[string]interface{} {
	m := map[string]interface{}{}
	for i := 0; i < n; i++ {
		m[fmt.Sprint("p", i)] = map[string]interface{}{"type": "string"}
	}
	return m
}

// TestPerfGate holds the allocations and bytes of the guard's hot paths to the
// checked-in baseline x 1.5 (see pkg/internal/perfgate). It fails when the
// Path goes back to a hash set per walk, when every container is memoized, or
// when a scalar container is walked element by element and allocates.
func TestPerfGate(t *testing.T) {
	cases := []struct {
		name string
		op   func() func()
	}{
		{"HasCycleMessages10k", func() func() { v := r106coreMessages(10000); return func() { HasCycle(v) } }},
		{"HasCycleBytes5MB", func() func() {
			v := map[string]interface{}{"data": make([]byte, 5<<20)}
			return func() { HasCycle(v) }
		}},
		{"HasCycleBytes5MBx50", func() func() {
			// 50 requests' worth: a fixed per-call cost shows against the count.
			v := map[string]interface{}{"data": make([]byte, 5<<20)}
			return func() {
				for i := 0; i < 50; i++ {
					HasCycle(v)
				}
			}
		}},
		{"HasCycleFloats100kx50", func() func() {
			v := map[string]interface{}{"embedding": make([]float64, 100000)}
			return func() {
				for i := 0; i < 50; i++ {
					HasCycle(v)
				}
			}
		}},
		{"HasCycleSmallMapsx100", func() func() {
			v := map[string]interface{}{"a": map[string]interface{}{"b": map[string]interface{}{"c": 1.0}}}
			return func() {
				for i := 0; i < 100; i++ {
					HasCycle(v)
				}
			}
		}},
		{"HasCycleFloats100k", func() func() {
			v := map[string]interface{}{"embedding": make([]float64, 100000)}
			return func() { HasCycle(v) }
		}},
		{"HasCycleProps2000", func() func() { v := perfProps(2000); return func() { HasCycle(v) } }},
		{"CheckMessages1k", func() func() { v := r106coreMessages(1000); return func() { _ = Check(v) } }},
		{"PathShallowEnterLeave", func() func() {
			// A path of a few containers, as in every JSON value: a stack,
			// no hash set (one allocation per Path, not a map per Path).
			ms := []map[string]interface{}{{"a": 1.0}, {"b": 2.0}, {"c": 3.0}, {"d": 4.0}}
			return func() {
				for i := 0; i < 100; i++ {
					p := New()
					var refs [4]Ref
					for j, m := range ms {
						refs[j], _ = p.Enter(m)
					}
					for j := len(ms) - 1; j >= 0; j-- {
						p.Leave(refs[j])
					}
				}
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			perfgate.Check(t, "internal/cycleguard/"+c.name, c.op())
		})
	}
}

// TestScaling holds the cost at 8n over the cost at n: linear walks stay near
// 8 (bound 14), and a scalar container must cost the same at every size (a
// walk over its elements is 8x slower at 8x the size, an O(n) pass invisible
// to allocation counts, so the time of two sizes is compared in one process).
func TestScaling(t *testing.T) {
	t.Run("HasCycleMessages", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "internal/cycleguard/HasCycleMessages", N: 250,
			Build: func(n int) func() { v := r106coreMessages(n); return func() { HasCycle(v) } }})
	})
	t.Run("HasCycleProps", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "internal/cycleguard/HasCycleProps", N: 250,
			Build: func(n int) func() { v := perfProps(n); return func() { HasCycle(v) } }})
	})
	t.Run("HasCycleScalarFloatsIsConstant", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "internal/cycleguard/HasCycleScalarFloatsIsConstant", N: 12500, Time: true, Max: 3,
			Build: func(n int) func() {
				v := map[string]interface{}{"embedding": make([]float64, n)}
				return func() { HasCycle(v) }
			}})
	})
	t.Run("HasCycleScalarBytesIsConstant", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "internal/cycleguard/HasCycleScalarBytesIsConstant", N: 655360, Time: true, Max: 3,
			Build: func(n int) func() {
				v := map[string]interface{}{"data": make([]byte, n)}
				return func() { HasCycle(v) }
			}})
	})
}
