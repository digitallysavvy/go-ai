package providerutils

import (
	"errors"
	"math/big"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// ladderStepsBound is the most values the budgets of one call may visit to
// reject a ladder of 40 levels at the production limit: about the probe (the
// work before re-entries count) plus a few visits per level. A walk that
// spends the whole limit visits about 2^22 values.
func ladderStepsBound() int {
	_, probe := cycleguard.WorkLimits()
	return 4*probe + 64*40
}

// ladderSteps runs f and returns the values its budgets visited.
func ladderSteps(f func()) int {
	stop := cycleguard.TrackBudgetsForTest()
	f()
	n := 0
	for _, b := range stop() {
		n += b.Steps()
	}
	return n
}

// A ladder (level k holds level k-1 twice) is rejected after work of the order
// of the probe, not of the whole limit: a caller-supplied ladder costs
// milliseconds, whatever the kind of its rungs.
func TestStringifyWithBigIntAndCyclesRejectsLaddersCheaply(t *testing.T) {
	rungs := map[string]func(b any) any{
		"map":                func(b any) any { return map[string]any{"a": b, "b": b} },
		"slice":              func(b any) any { return []any{b, b} },
		"array":              func(b any) any { return [2]any{b, b} },
		"pointer to map":     func(b any) any { m := map[string]any{"a": b, "b": b}; return &m },
		"pointer to slice":   func(b any) any { s := []any{b, b}; return &s },
		"pointer to struct":  func(b any) any { return &bigIntLadderNode{b, b} },
		"struct":             func(b any) any { return bigIntLadderNode{b, b} },
		"slice of structs":   func(b any) any { return []bigIntLadderNode{{b, b}} },
		"map of struct":      func(b any) any { return map[string]bigIntLadderNode{"n": {b, b}} },
		"big int under maps": func(b any) any { return map[string]any{"n": big.NewInt(1), "a": b, "b": b} },
	}
	for name, rung := range rungs {
		t.Run(name, func(t *testing.T) {
			var v any = "leaf"
			for i := 0; i < 40; i++ {
				v = rung(v)
			}
			var err error
			steps := ladderSteps(func() { _, err = StringifyWithBigIntAndCycles(v) })
			if !errors.Is(err, jsonstr.ErrSharedValueTooLarge) {
				t.Fatalf("err %v; want ErrSharedValueTooLarge", err)
			}
			if bound := ladderStepsBound(); steps > bound {
				t.Fatalf("%d values visited to reject the ladder, want at most %d", steps, bound)
			}
			t.Logf("%d values visited", steps)
		})
	}
}

// The option readers' entry points reject (or bound) a ladder inside provider
// options after work of the order of the probe.
func TestOptionEntryPointsRejectLaddersCheaply(t *testing.T) {
	for _, l := range adversarial.Ladders {
		po := map[string]interface{}{"p": map[string]interface{}{"x": l.Build(40), "n": 3}}
		entries := map[string]func(){
			"ParseProviderOptions": func() {
				_, _ = ParseProviderOptions("p", po, OptionSchema{"n": OptNumber})
			},
			"NormalizeOptionsJSON":          func() { _ = NormalizeOptionsJSON(po) },
			"CheckProviderOptionsEncodable": func() { _ = CheckProviderOptionsEncodable(po, "p") },
			"CheckOptionCycle":              func() { _ = CheckOptionCycle("p", po["p"]) },
		}
		for name, f := range entries {
			t.Run(l.Name+"/"+name, func(t *testing.T) {
				steps, bound := ladderSteps(f), ladderStepsBound()
				if steps > bound {
					t.Fatalf("%d values visited, want at most %d", steps, bound)
				}
				t.Logf("%d values visited", steps)
			})
		}
	}
}
