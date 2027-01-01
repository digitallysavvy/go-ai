package cycleguard

import (
	"sync"
	"sync/atomic"
)

// The test hook of the budget (round 116): the one place where the work limit
// (WorkLimit, 2^22) and the probe start (65,536) can be changed, so that a
// model of the budget can enumerate small values at small limits. Production
// code never calls it: every walker still passes WorkLimit to NewBudget, and
// NewBudget swaps it for the installed value. Tests that install it must not
// run in parallel with other tests of their package.
var hook struct {
	mu           sync.Mutex
	on, track    bool
	limit, probe int
	made         []*Budget
}

// SetWorkLimitForTest makes every Budget created with the production limit
// (WorkLimit) use limit instead, with the probe start scaled with it
// (limit/64, at least 1; 2^22 gives 65,536). It returns the function that
// restores the production values (call it from t.Cleanup).
func SetWorkLimitForTest(limit int) (restore func()) {
	if limit < 1 {
		limit = 1
	}
	hook.mu.Lock()
	pon, plimit, pprobe := hook.on, hook.limit, hook.probe
	hook.on, hook.limit, hook.probe = true, limit, max(1, limit>>6)
	hook.mu.Unlock()
	return func() {
		hook.mu.Lock()
		hook.on, hook.limit, hook.probe = pon, plimit, pprobe
		hook.mu.Unlock()
	}
}

// WorkLimits reports the limit and the probe start a Budget created with
// WorkLimit gets now (the production values unless a test installed others).
func WorkLimits() (limit, probe int) {
	hook.mu.Lock()
	defer hook.mu.Unlock()
	if hook.on {
		return hook.limit, hook.probe
	}
	return WorkLimit, budgetProbe
}

// TrackBudgetsForTest records every Budget created from now on; the returned
// function stops recording and returns them (in creation order).
func TrackBudgetsForTest() (stop func() []*Budget) {
	hook.mu.Lock()
	hook.track, hook.made = true, nil
	hook.mu.Unlock()
	return func() []*Budget {
		hook.mu.Lock()
		defer hook.mu.Unlock()
		out := hook.made
		hook.track, hook.made = false, nil
		return out
	}
}

// OpenDepth is the number of re-visits Enter has opened and Leave has not
// closed: 0 whenever a walk has ended, on every return path.
func (b *Budget) OpenDepth() int {
	if b == nil {
		return 0
	}
	return b.open
}

// Steps is the number of Work calls that recorded work: about the number of
// values the walk visited (a re-visit answered by Reuse counts one).
func (b *Budget) Steps() int {
	if b == nil {
		return 0
	}
	return b.calls
}

// Limit is the limit the Budget stops at (after the test hook).
func (b *Budget) Limit() int {
	if b == nil {
		return 0
	}
	return b.limit
}

// The step bound (round 116, boxed values): a test that feeds a walker a value
// it must reject after bounded work (a ladder) cannot tell "never ends" from
// "slow" by time. With a bound installed, a Budget panics once its work passes
// it and a StepCounter once it has counted that many steps; the model recovers
// the panic (IsStepBound) and reports the walk as unbounded. Production code
// has no bound (0) and pays one comparison.
var stepBound atomic.Int64

type stepBoundPanic struct{ steps int64 }

func (p stepBoundPanic) Error() string {
	return "cycleguard: a walk passed the step bound of the test hook"
}

// SetStepBoundForTest installs the bound (0: none) and returns the function
// that removes it. Budgets and StepCounters created after the call use it.
func SetStepBoundForTest(bound int) (restore func()) {
	prev := stepBound.Swap(int64(bound))
	return func() { stepBound.Store(prev) }
}

// IsStepBound reports whether a recovered panic value is the step bound's.
func IsStepBound(recovered any) bool {
	_, ok := recovered.(stepBoundPanic)
	return ok
}

// StepCounter counts the steps of a walk that has no Budget (a pure check, a
// copy): under a test bound it panics when the walk passes it. The zero value
// has no bound; NewStepCounter reads the installed one.
type StepCounter struct{ n, bound int64 }

// NewStepCounter returns a counter with the bound installed now (none in
// production).
func NewStepCounter() StepCounter { return StepCounter{bound: stepBound.Load()} }

// Step counts one step.
func (s *StepCounter) Step() {
	s.n++
	if s.bound > 0 && s.n > s.bound {
		panic(stepBoundPanic{s.n})
	}
}

// Steps is the number of steps counted.
func (s *StepCounter) Steps() int { return int(s.n) }
