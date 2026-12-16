package bridges

import "testing"

// Go-only runBridge cases: the TS disconnect-timeout cases in a node process
// that is not scheduled for longer than the bridge's timer (the event loop is
// blocked right after the host closed its socket, or right after the bridge's
// close handler ran). A case that slept against the bridge's timer then saw
// its sleep's timer run before the bridge read the close (the timers phase
// runs before the poll phase), which is how disconnect-timeout-aborts failed
// once in a whole-package run under load; a reconnect racing the timer
// would lose it.
func TestRunBridgeDisconnectTimeoutStarved(t *testing.T) {
	node := requireNode(t)
	for _, key := range []string{
		"disconnect-timeout-aborts-starved",
		"disconnect-timeout-reconnect-in-time-starved",
		"disconnect-timeout-suspend-starved",
	} {
		t.Run(key, func(t *testing.T) { runBridgeCase(t, node, key) })
	}
}
