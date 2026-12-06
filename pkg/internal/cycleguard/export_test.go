package cycleguard

import "reflect"

// WalkSteps walks v in the named view of the cycle walk (json, fmt, tags,
// plain) and returns the steps it took and the error that stopped it. The
// external tests (which may import the adversarial harness, which imports this
// package) reach the walk only through it.
func WalkSteps(view string, v any) (int, error) {
	w := &cycleWalk{path: New(), done: map[Ref]struct{}{}}
	switch view {
	case "json":
		w.json = true
	case "tags":
		w.tags = true
	case "plain":
		w.plain = true
	}
	if w.walk(reflect.ValueOf(v)) {
		return w.steps, w.err
	}
	return w.steps, nil
}

// BudgetProbe and SatAdd are the budget's unexported names the external tests read.
const BudgetProbe = budgetProbe

var SatAdd = satAdd

// SetBudgetWork, SetBudgetProbe and BudgetProbeOf reach the unexported
// counters of a Budget.
func SetBudgetWork(b *Budget, n int)  { b.work = n }
func SetBudgetProbe(b *Budget, n int) { b.probe = n }
func BudgetProbeOf(b *Budget) int     { return b.probe }

// RefPtr is the address a Ref names.
func RefPtr(r Ref) uintptr { return r.ptr }
