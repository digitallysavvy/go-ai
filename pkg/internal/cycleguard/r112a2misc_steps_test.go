package cycleguard_test

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The done memo of cycleWalk: a shared DAG is walked once per node. The CPU
// bound of the matrix does not see a memo-less walk of shared-dag-ladder-14
// (2^14 visits take milliseconds), so the walk counts its steps.
func TestR112a2miscWalkVisitsASharedDAGOncePerNode(t *testing.T) {
	// views: the json view (check), the fmt view, the validator view
	// (tags) and the container view (plain).
	views := []struct{ name string }{{"json"}, {"fmt"}, {"tags"}, {"plain"}}
	// Steps measured with the memo at 12 levels (round 112): map 53, slice 53,
	// pointer 57, struct 56 (the same in every view that reaches them); the
	// caps are about twice that.
	caps := map[string]int{"map": 110, "slice": 110, "pointer": 115, "struct": 115}
	for _, v := range views {
		for _, l := range adversarial.Ladders {
			if v.name == "plain" && (l.Name == "pointer" || l.Name == "struct") {
				// the container view takes a struct as a leaf: one pointer
				// ladder step, nothing below to share.
				continue
			}
			if v.name == "tags" && l.Name == "map" {
				continue // the validator view does not dive into a map without a dive tag
			}
			if v.name == "tags" && l.Name == "slice" {
				continue
			}
			l, v := l, v
			t.Run(v.name+"/"+l.Name, func(t *testing.T) {
				adversarial.AssertLinearSteps(t, "cycleguard.cycleWalk.walk ("+v.name+" view)", l.Name, 12, caps[l.Name], func(levels int) int {
					steps, err := cycleguard.WalkSteps(v.name, l.Build(levels))
					if err != nil {
						t.Fatalf("ladder of %d levels reported a cycle: %v", levels, err)
					}
					return steps
				})
			})
		}
	}
}
