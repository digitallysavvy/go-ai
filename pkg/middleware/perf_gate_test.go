package middleware

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

// perfOptions is r107rtRealistic (the input of BenchmarkR107rtDeepMerge)
// repeated for n providers.
func perfOptions(n int) (base, over map[string]interface{}) {
	mk := func(p string, off int) map[string]interface{} {
		m := map[string]interface{}{}
		for i := 0; i < 6; i++ {
			m[fmt.Sprintf("%s%d", p, i+off)] = float64(i)
		}
		m["nested"] = map[string]interface{}{"a": 1.0, "b": "x", "c": map[string]interface{}{"d": true, "e": 2.0}}
		return m
	}
	base, over = map[string]interface{}{}, map[string]interface{}{}
	for i := 0; i < n; i++ {
		k := fmt.Sprint("provider", i)
		base[k], over[k] = mk("o", 0), mk("o", 3)
	}
	return
}

// TestPerfGate holds the allocations and bytes of the per-request provider
// options merge to the baseline x 1.5. It fails when the merge path goes back
// to a hash-set cycleguard.Path (a map per merge) instead of the frame slice.
func TestPerfGate(t *testing.T) {
	t.Run("DeepMergeRealistic", func(t *testing.T) {
		base, over := r107rtRealistic()
		perfgate.Check(t, "middleware/DeepMergeRealistic", func() { _ = deepMergeProviderOptions(base, over) })
	})
	t.Run("DeepMergeOneProviderOneKey", func(t *testing.T) {
		// The smallest merge that enters a nested override object: the fixed
		// cost of the path (a map per merge, a Path value) is most of it.
		base := map[string]interface{}{"openai": map[string]interface{}{"a": 1.0}}
		over := map[string]interface{}{"openai": map[string]interface{}{"b": 2.0}}
		perfgate.Check(t, "middleware/DeepMergeOneProviderOneKey", func() { _ = deepMergeProviderOptions(base, over) })
	})
	t.Run("DeepMergeOneProviderOneKeyx100", func(t *testing.T) {
		// A request merges many small option objects (one per message).
		base := map[string]interface{}{"openai": map[string]interface{}{"a": 1.0}}
		over := map[string]interface{}{"openai": map[string]interface{}{"b": 2.0}}
		perfgate.Check(t, "middleware/DeepMergeOneProviderOneKeyx100", func() {
			for i := 0; i < 100; i++ {
				_ = deepMergeProviderOptions(base, over)
			}
		})
	})
	t.Run("DeepMergeSmallx100", func(t *testing.T) {
		base := map[string]interface{}{"openai": map[string]interface{}{"a": 1.0, "n": map[string]interface{}{"x": 1.0}}}
		over := map[string]interface{}{"openai": map[string]interface{}{"b": 2.0, "n": map[string]interface{}{"y": 2.0}}}
		perfgate.Check(t, "middleware/DeepMergeSmallx100", func() {
			for i := 0; i < 100; i++ {
				_ = deepMergeProviderOptions(base, over)
			}
		})
	})
	t.Run("DeepMergeDeep", func(t *testing.T) {
		// A chain of 30 nested override objects, each with one key on each side.
		chain := func(key string) map[string]interface{} {
			m := map[string]interface{}{"leaf": key}
			for i := 0; i < 30; i++ {
				m = map[string]interface{}{key + fmt.Sprint(i): 1.0, "n": m}
			}
			return map[string]interface{}{"openai": m}
		}
		base, over := chain("b"), chain("b")
		perfgate.Check(t, "middleware/DeepMergeDeep", func() { _ = deepMergeProviderOptions(base, over) })
	})
	t.Run("DeepMergeSmall", func(t *testing.T) {
		// The common case: one provider, a handful of keys.
		base := map[string]interface{}{"openai": map[string]interface{}{"a": 1.0, "n": map[string]interface{}{"x": 1.0}}}
		over := map[string]interface{}{"openai": map[string]interface{}{"b": 2.0, "n": map[string]interface{}{"y": 2.0}}}
		perfgate.Check(t, "middleware/DeepMergeSmall", func() { _ = deepMergeProviderOptions(base, over) })
	})
}

// TestScaling holds the merge to linear in the number of providers.
func TestScaling(t *testing.T) {
	perfgate.CheckScaling(t, perfgate.Scale{ID: "middleware/DeepMerge", N: 25, Build: func(n int) func() {
		base, over := perfOptions(n)
		return func() { _ = deepMergeProviderOptions(base, over) }
	}})
}
