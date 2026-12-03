package claudecode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// Round 116 lifecycle sweep: every exit event of a turn must release the
// session's state (see bridgetest.RunSessionLifecycle).
func TestR116SweepLifecycleSession(t *testing.T) {
	bridgetest.RunSessionLifecycle(t, func(t *testing.T, ch *bridge.Channel) harness.Session {
		return newSession(sessionOptions{sessionID: "s1", channel: ch, sandboxHomeDir: "/home/user", sandbox: bridgetest.NewSandbox()})
	}, bridgetest.LifecycleOptions{StampStartID: true, FinishAfterError: true})
}
