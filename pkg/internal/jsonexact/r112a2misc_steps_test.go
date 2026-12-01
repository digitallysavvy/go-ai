package jsonexact

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// sentinelWalk remembers every pointer it has entered (seen): a pointer shared
// many times is walked once. Maps and slices are not memoized by this walker
// (it runs on a freshly decoded value, which has no sharing); only the pointer
// and struct ladders are meaningful here. The CPU bound of the matrix does not
// catch a memo-less walk of a shared DAG at the size of shared-dag-ladder-14.
func TestR112a2miscSentinelWalkVisitsASharedPointerOnce(t *testing.T) {
	caps := map[string]int{"pointer": 108, "struct": 106}
	for _, l := range adversarial.Ladders {
		cap, ok := caps[l.Name]
		if !ok {
			continue
		}
		l, cap := l, cap
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "jsonexact.sentinelWalk.value", l.Name, 12, cap, func(levels int) int {
				w := &sentinelWalk{seen: map[uintptr]bool{}}
				// settable: reach the value through a pointer
				v := l.Build(levels)
				pv := reflect.New(reflect.TypeOf(v))
				pv.Elem().Set(reflect.ValueOf(v))
				w.value(pv, 0)
				return w.steps
			})
		})
	}
}
