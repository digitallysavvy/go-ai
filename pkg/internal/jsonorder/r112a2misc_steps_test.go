package jsonorder

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// isCyclic memoizes fully explored references (done): a shared DAG is walked
// once per node. The CPU bound of the matrix does not catch a memo-less walk
// of shared-dag-ladder-14, so the walk counts its steps.
func TestR112a2miscIsCyclicVisitsASharedDAGOncePerNode(t *testing.T) {
	for _, l := range adversarial.Ladders {
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "jsonorder.isCyclic.walk", l.Name, 12, r112a2miscIsCyclicCap[l.Name], func(levels int) int {
				var steps int
				cyclic := isCyclic(l.Build(levels), &steps)
				if cyclic {
					t.Fatalf("ladder of %d levels reported cyclic", levels)
				}
				return steps
			})
		})
	}
}

// Caps: about twice the steps measured with the memo at 12 levels.
var r112a2miscIsCyclicCap = map[string]int{"map": 102, "slice": 102, "pointer": 106, "struct": 104}
