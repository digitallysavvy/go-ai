package policy

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// toolCloner copies a shared value once (memo): a shared DAG costs a number of
// steps linear in its nodes. The CPU bound of the matrix does not catch a
// memo-less copy of shared-dag-ladder-14 (and the copy would also lose the
// sharing), so the cloner counts its steps. The map and slice ladders take the
// JSON fast path of value; the pointer and struct ladders take reflected.
func TestR112a2miscToolClonerCopiesASharedDAGOncePerNode(t *testing.T) {
	caps := map[string]int{"map": 52, "slice": 52, "pointer": 108, "struct": 106}
	for _, l := range adversarial.Ladders {
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "policy.toolCloner (value, reflected)", l.Name, 12, caps[l.Name], func(levels int) int {
				c := &toolCloner{memo: map[toolCloneKey]reflect.Value{}}
				c.value(l.Build(levels))
				return c.steps
			})
		})
	}
}
