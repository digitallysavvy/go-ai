package claudecode_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
)

// v0.5.2 lifecycle state carries a legacy token instead of a private key. It
// is never attached to, but the bridge it names can still hold the port, so
// the respawn stops it by the recorded pid first (TS d84bf245a0 stops it after
// every failed attach; there the attach is always tried).
func TestR100carryaTokenCoordinatesStopRecordedBridgeBeforeRespawn(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: claudecode.R91carryTestKeys.PublicKey})
	t.Cleanup(srv.Close)
	ts := newTestSandbox(srv)
	wireSpawn(ts)
	sandbox := &portcarryharKillSandbox{testSandbox: ts, spawnsAt: map[string]int{}}

	h, err := claudecode.New(claudecode.Settings{StartupTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	resume, err := harness.NewResumeSessionState(claudecode.HarnessID, map[string]any{
		"bridge": map[string]any{"port": 4319, "token": "legacy", "lastSeenEventId": 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{
		SessionID: "s1", SandboxSession: sandbox, SessionWorkDir: "/workdir", ResumeFrom: resume,
	})
	if err != nil {
		t.Fatalf("DoStart: %v", err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })

	sandbox.mu.Lock()
	defer sandbox.mu.Unlock()
	var kill string
	for _, c := range sandbox.cmds {
		if strings.HasPrefix(c, "kill -TERM") {
			kill = c
		}
	}
	if kill != "kill -TERM 4242 4243" {
		t.Fatalf("kill command = %q (commands %q)", kill, sandbox.cmds)
	}
	if n := sandbox.spawnsAt[kill]; n != 0 {
		t.Fatalf("the bridge was stopped after %d spawn(s); it must be stopped before the respawn", n)
	}
}
