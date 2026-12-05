package harnessutil

import "time"

// r116integProductCaps holds the product deadlines (package variables are
// initialized before init runs), for the test that proves a slow legitimate
// write succeeds at them.
var r116integProductCaps = [4]time.Duration{guardedWriteCapWrite, guardedWriteCapProbe, guardedWriteCapReplaceable, guardedWriteCapSize}

// r116integUseProductCaps sets the product deadlines for one test.
func r116integUseProductCaps(t interface{ Cleanup(func()) }) {
	old := [4]time.Duration{guardedWriteCapWrite, guardedWriteCapProbe, guardedWriteCapReplaceable, guardedWriteCapSize}
	guardedWriteCapWrite, guardedWriteCapProbe, guardedWriteCapReplaceable, guardedWriteCapSize = r116integProductCaps[0], r116integProductCaps[1], r116integProductCaps[2], r116integProductCaps[3]
	t.Cleanup(func() {
		guardedWriteCapWrite, guardedWriteCapProbe, guardedWriteCapReplaceable, guardedWriteCapSize = old[0], old[1], old[2], old[3]
	})
}

// The guard's sandbox-command deadlines (30 / 15 / 10 / 10 s) are product
// limits for one write. In this package's tests hundreds of guard scripts run
// side by side, and on a loaded host (load 50 to 120) one ordinary write of
// TestR116verifyguardOrdinaryEditMatrix ran past the 30 s cap and failed on
// the deadline: the machine's load, not the guard. The tests run with longer
// caps; a test about a deadline sets its own value and restores this one
// (TestR116verifyguardSlowLegitimateWriteSucceedsAtDefaultDeadlines uses the
// product values). No test reads the default values (the write script's own
// limit, guardedWriteScriptSeconds, follows guardedWriteCapWrite).
func init() {
	guardedWriteCapWrite = 3 * time.Minute
	guardedWriteCapProbe = 2 * time.Minute
	guardedWriteCapReplaceable = 2 * time.Minute
	guardedWriteCapSize = 2 * time.Minute
}
