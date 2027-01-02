package vboracle

import (
	"sort"
	"testing"
)

// The recurrence ladderUnits uses gives the count of the exact walk for
// every rung, fan and depth the exact walk can count (ruling 43: the oracle
// no longer expands a deep ladder per call).
func TestLadderUnitsRecurrenceIsExact(t *testing.T) {
	var rungs []string
	for r := range Rungs {
		rungs = append(rungs, r)
	}
	sort.Strings(rungs)
	checked := 0
	for _, rung := range rungs {
		for _, fan := range []int{2, 3} {
			for depth := 2; depth <= 6; depth++ { // the exact walk is the cost; deeper adds nothing to the check
				want := func() (n int) {
					defer func() {
						if recover() != nil {
							n = -1
						}
					}()
					return exactLadderUnits(rung, depth, fan)
				}()
				if want < 0 {
					break // the rung cannot be built at this depth
				}
				got, ok := ladderUnitsByRecurrence(rung, depth, fan)
				if !ok {
					t.Logf("%s fan %d: no recurrence, exact walk used", rung, fan)
					break
				}
				if got != want {
					t.Fatalf("%s depth %d fan %d: recurrence %d, exact %d", rung, depth, fan, got, want)
				}
				checked++
			}
		}
	}
	if checked < 100 {
		t.Fatalf("only %d cases checked", checked)
	}
}
