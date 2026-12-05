package acp

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

func TestR116crharnessACPSessionLifecycle(t *testing.T) {
	bridgetest.RunSessionLifecycle(t, func(t *testing.T, ch *bridge.Channel) harness.Session {
		return newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
	}, bridgetest.LifecycleOptions{FinishAfterError: true, Skip: []string{"detach-mid-turn"}, Dialect: func(mb *bridgetest.MemBridge) {
		// the ACP bridge closes the socket after it handled stop / destroy
		mb.OnHostFrame(func(ft string) {
			switch ft {
			case "stop", "destroy":
				mb.Drop(1000, "bye")
			case "abort":
				// the ACP bridge ends an aborted turn with its finally-block finish
				mb.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
					"totalUsage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 1}}})
			}
		})
	}})
}
