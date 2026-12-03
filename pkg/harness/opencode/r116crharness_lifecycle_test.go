package opencode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

func TestR116crharnessOpencodeSessionLifecycle(t *testing.T) {
	bridgetest.RunSessionLifecycle(t, func(t *testing.T, ch *bridge.Channel) harness.Session {
		return newSession(sessionParams{sessionID: "s1", channel: ch, sandboxHomeDir: "/home/user", sandbox: bridgetest.NewSandbox()})
	}, bridgetest.LifecycleOptions{FinishAfterError: true, DrainAbortedTurn: true})
}
