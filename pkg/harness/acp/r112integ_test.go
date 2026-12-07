package acp

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// CreateACP validates CustomExtensionMethods and WriteProtectedPaths; the
// bridge configuration built at DoStart must carry the validated values even
// when the caller rewrites its own slices after CreateACP returned (a
// built-in method name written into the caller's slice afterwards would
// otherwise reach the bridge unchecked).
func TestR112integValidatedSlicesAreTheSentSlices(t *testing.T) {
	methods := []string{"example/task"}
	paths := []string{"secrets/.env"}
	srv := newServer(t, "cem-token", func(*bridgetest.Turn, map[string]any) {})
	sandbox := newFakeSandbox(srv)
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.CustomExtensionMethods = methods
		s.WriteProtectedPaths = paths
	}))
	if err != nil {
		t.Fatal(err)
	}
	methods[0] = "session/request_permission"
	paths[0] = "../escaped"
	sess, err := h.DoStart(context.Background(), harness.StartOptions{
		SessionID: "cem-session", SessionWorkDir: "/workspace/user-project", SandboxSession: sandbox,
	})
	if err != nil {
		t.Fatal(err)
	}
	sandbox.mu.Lock()
	got := sandbox.spawnEnvs[len(sandbox.spawnEnvs)-1][BridgeConfigurationEnv]
	sandbox.mu.Unlock()
	_ = sess.DoDestroy(context.Background())
	if strings.Contains(got, "session/request_permission") || !strings.Contains(got, `"customExtensionMethods":["example/task"]`) {
		t.Errorf("bridge configuration carries the caller's later edit of CustomExtensionMethods: %s", got)
	}
	if strings.Contains(got, "../escaped") || !strings.Contains(got, "secrets/.env") {
		t.Errorf("bridge configuration carries the caller's later edit of WriteProtectedPaths: %s", got)
	}
}
