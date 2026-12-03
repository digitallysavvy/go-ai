package cycleguard

import "sync"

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

// Limit is the limit the Budget stops at (after the test hook).
func (b *Budget) Limit() int {
	if b == nil {
		return 0
	}
	return b.limit
}
