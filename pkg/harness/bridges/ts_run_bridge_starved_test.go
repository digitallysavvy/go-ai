package bridges

import "testing"

// Go-only runBridge cases: the TS disconnect-timeout cases in a node process
// that is not scheduled for longer than the case waits (the event loop is
// blocked right after the host closed its socket). A case that slept against
// the bridge's timer then saw the sleep's timer run before the bridge read the
// close (the timers phase runs before the poll phase), which is how
// disconnect-timeout-aborts failed once in a whole-package run under load.
func TestRunBridgeDisconnectTimeoutStarved(t *testing.T) {
	node := requireNode(t)
	t.Run("disconnect-timeout-aborts-starved", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-aborts-starved") })
}
