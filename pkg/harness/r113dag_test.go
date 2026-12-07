package harness

import (
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func TestR113dagHasNonFiniteVisitsASharedDAGOncePerNode(t *testing.T) {
	for _, l := range adversarial.Ladders {
		if l.Name != "map" && l.Name != "slice" {
			continue // generic JSON values only
		}
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "hasNonFiniteDone", l.Name, 12, 120, func(levels int) int {
				var done cycleguard.Done
				if hasNonFiniteDone(l.Build(levels), 0, &done) {
					t.Fatal("finite ladder reported non-finite")
				}
				return done.Calls()
			})
		})
	}
	// a NaN at the bottom of a shared ladder is found, at depth 0 and below
	m := map[string]any{"v": math.NaN()}
	for i := 0; i < 40; i++ {
		m = map[string]any{"a": m, "b": m}
	}
	if !hasNonFinite(m, 0) {
		t.Fatal("NaN not found")
	}
}
