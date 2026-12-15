package claudecode_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
)

// kill-audit-2 H-1: on a sandbox that runs on the host, DoStart never kills
// the recorded bridge by pid. It asks the bridge to exit (an authenticated
// `destroy`), or reports it.

var hostKillWord = regexp.MustCompile(`(^|[^A-Za-z0-9_])kill([^A-Za-z0-9_]|$)`)

func hostAssertNoKill(t *testing.T, s *portcarryharKillSandbox) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.cmds {
		if hostKillWord.MatchString(c) {
			t.Fatalf("host sandbox received %q (all %q)", c, s.cmds)
		}
	}
}

// v0.5.2 token coordinates carry no key to ask the bridge with: on the host
// the still-running bridge is reported, not killed, and nothing is spawned.
func TestHostTokenCoordinatesReportRunningBridgeWithoutKill(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: claudecode.R91carryTestKeys.PublicKey})
	t.Cleanup(srv.Close)
	ts := newTestSandbox(srv)
	wireSpawn(ts)
	sandbox := &portcarryharKillSandbox{testSandbox: ts, spawnsAt: map[string]int{}, host: true}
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
	if err == nil {
		_ = sess.DoDestroy(context.Background())
		t.Fatal("DoStart succeeded")
	}
	var running *bridge.PreviousBridgeRunningError
	if !errors.As(err, &running) || running.PID != 4242 || !strings.HasSuffix(running.BridgeStateDir, "/bridge") {
		t.Fatalf("err = %v, want a PreviousBridgeRunningError for pid 4242", err)
	}
	hostAssertNoKill(t, sandbox)
	if ts.SpawnCount() != 0 {
		t.Fatalf("SpawnCount = %d", ts.SpawnCount())
	}
}

// A failed attach on the host asks the recorded bridge to exit with a
// `destroy` frame over a fresh authenticated connection; once it is gone the
// replacement is spawned. No kill command is issued.
func TestHostFailedAttachAsksBridgeToExitThenRespawns(t *testing.T) {
	var sandbox *portcarryharKillSandbox
	var mu sync.Mutex
	var frames []string
	srv := bridgetest.NewServer(bridgetest.Options{
		PublicKey:  claudecode.R91carryTestKeys.PublicKey,
		RefuseConn: func(n int) bool { return n == 1 }, // the attach
		OnFrame: func(frameType string) {
			mu.Lock()
			frames = append(frames, frameType)
			mu.Unlock()
			if frameType == "destroy" {
				sandbox.mu.Lock()
				sandbox.gone = true
				sandbox.cmds = append(sandbox.cmds, "<destroy frame>")
				sandbox.spawnsAt["<destroy frame>"] = sandbox.SpawnCount()
				sandbox.mu.Unlock()
			}
		},
	})
	t.Cleanup(srv.Close)
	ts := newTestSandbox(srv)
	wireSpawn(ts)
	sandbox = &portcarryharKillSandbox{testSandbox: ts, spawnsAt: map[string]int{}, host: true}

	h, err := claudecode.New(claudecode.Settings{StartupTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	resume, err := harness.NewResumeSessionState(claudecode.HarnessID, map[string]any{
		"bridge": map[string]any{"port": 4319, "privateKey": claudecode.R91carryTestKeys.PrivateKey, "lastSeenEventId": 0},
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

	hostAssertNoKill(t, sandbox)
	sandbox.mu.Lock()
	at, asked := sandbox.spawnsAt["<destroy frame>"]
	sandbox.mu.Unlock()
	if !asked {
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("no destroy frame reached the bridge (frames %q)", frames)
	}
	if at != 0 {
		t.Fatalf("the bridge was asked to exit after %d spawn(s); it must be before the respawn", at)
	}
	if ts.SpawnCount() != 1 {
		t.Fatalf("SpawnCount = %d, want 1", ts.SpawnCount())
	}
}
