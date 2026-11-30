package ai

import (
	"sort"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

// The inputs are the ones of the round-106 benchmarks (r106core_bench_test.go,
// r106integ_bench_test.go), with the counts cut to keep the -race run short.

// TestPerfGate holds the allocations and bytes of the deep copies and the
// canonical encoding to the baseline x 1.5.
func TestPerfGate(t *testing.T) {
	big := r106coreBig
	hist := r106coreBenchHistory(2000)
	histMap := map[string]interface{}{"h": hist}
	schemaMap := r106coreBenchSchema(500)
	cases := map[string]func(){
		"CanonicalBig5MB":     func() { _, _ = canonicalJSON(big) },
		"CanonicalHistory2k":  func() { _, _ = canonicalJSON(histMap) },
		"CloneSchema500":      func() { cloneSchemaMap(schemaMap) },
		"CloneUIHistory2k":    func() { cloneUIValue(hist) },
		"CloneApprovalBig5MB": func() { cloneApprovalJSON(big) },
		"CloneChunkSmall": func() {
			cloneUIMessageChunk(UIMessageChunk{"type": "text-delta", "id": "1", "delta": "hi", "providerMetadata": map[string]interface{}{"x": map[string]interface{}{"y": 1.0}}})
		},
	}
	for name, c := range r106integChunks() {
		chunk := c
		cases["CloneChunk_"+name] = func() { cloneUIMessageChunk(chunk) }
	}
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t.Run(n, func(t *testing.T) { perfgate.Check(t, "ai/"+n, cases[n]) })
	}
}

// TestScaling holds the copies to linear (bound 14 at 8x the size).
func TestScaling(t *testing.T) {
	t.Run("CloneUIHistory", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "ai/CloneUIHistory", N: 250, Build: func(n int) func() {
			h := r106coreBenchHistory(n)
			return func() { cloneUIValue(h) }
		}})
	})
	t.Run("CanonicalHistory", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "ai/CanonicalHistory", N: 250, Build: func(n int) func() {
			h := map[string]interface{}{"h": r106coreBenchHistory(n)}
			return func() { _, _ = canonicalJSON(h) }
		}})
	})
	t.Run("CloneSchema", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "ai/CloneSchema", N: 62, Build: func(n int) func() {
			s := r106coreBenchSchema(n)
			return func() { cloneSchemaMap(s) }
		}})
	})
}

// TestPerfGateRelative holds each copy to 2x the pre-guard implementation kept
// for the round-106 differential tests (r106coreOld_*): the round-106 rule.
func TestPerfGateRelative(t *testing.T) {
	hist := r106coreBenchHistory(500)
	schemaMap := r106coreBenchSchema(200)
	for name, c := range r106integChunks() {
		chunk := c
		perfgate.CheckRelative(t, "ai/CloneChunkVsOld_"+name, func() { cloneUIMessageChunk(chunk) }, func() { r106coreOld_cloneUIMessageChunk(chunk) }, 2)
	}
	perfgate.CheckRelative(t, "ai/CloneUIHistoryVsOld", func() { cloneUIValue(hist) }, func() { r106coreOld_cloneUIValue(hist) }, 2)
	perfgate.CheckRelative(t, "ai/CloneSchemaVsOld", func() { cloneSchemaMap(schemaMap) }, func() { r106coreOld_cloneSchemaMap(schemaMap) }, 2)
}
