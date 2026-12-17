package acp

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
)

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > constructs the default v1 harness synchronously without reading assets
func TestTSACPHarnessConstructsDefaultV1Synchronously(t *testing.T) {
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp" }))
	if err != nil {
		t.Fatal(err)
	}
	if h.SpecificationVersion() != "harness-v1" || h.HarnessID() != "codex-acp" {
		t.Fatalf("version %q id %q", h.SpecificationVersion(), h.HarnessID())
	}
	if n := len(h.BuiltinTools()); n != 0 {
		t.Fatalf("builtinTools = %v, want empty", h.BuiltinTools())
	}
	if !harness.SupportsBuiltinToolApprovals(h) || harness.SupportsBuiltinToolFiltering(h) {
		t.Fatal("want approvals true, filtering false")
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > requires credential environment and brokering settings together
func TestTSACPHarnessRequiresCredentialEnvAndBrokeringTogether(t *testing.T) {
	const want = "ACP credentialEnv and credentialBrokering must be configured together."
	for name, mut := range map[string]func(*Settings){
		"credentialEnv only": func(s *Settings) { s.CredentialEnv = []string{"CODEX_API_KEY"} },
		"brokering only": func(s *Settings) {
			s.CredentialBrokering = func(env, sandboxEnv, headers map[string]string) []harness.RequestTransformation { return nil }
		},
	} {
		_, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp"; mut(s) }))
		if err == nil || err.Error() != want {
			t.Errorf("%s: error = %v, want %q", name, err, want)
		}
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > rejects unstable harness id %j
func TestTSACPHarnessRejectsUnstableHarnessID(t *testing.T) {
	for _, id := range []string{"CodexACP", "codex_acp", "codex/acp", "codex--acp", ""} {
		_, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = id }))
		if err == nil || !strings.Contains(err.Error(), "stable kebab-case identifier") {
			t.Errorf("%q: error = %v", id, err)
		}
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > reserves the host-tool MCP server name
func TestTSACPHarnessReservesHostToolMCPServerName(t *testing.T) {
	_, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "codex-acp"
		s.MCPServers = map[string]any{"ai-sdk-harness-tools": map[string]any{}}
	}))
	if err == nil || !strings.Contains(err.Error(), "reserved for HarnessAgent tools") {
		t.Fatalf("error = %v", err)
	}
}

func tsACPCodexMapping() *PermissionModeMapping {
	return &PermissionModeMapping{
		AllowReads: &PermissionModeTarget{Type: "session-mode", ModeID: "read-only"},
		AllowEdits: &PermissionModeTarget{Type: "session-mode", ModeID: "agent"},
		AllowAll:   &PermissionModeTarget{Type: "session-mode", ModeID: "agent-full-access"},
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > advertises approvals with and without a complete mapping
func TestTSACPHarnessAdvertisesApprovalsWithAndWithoutCompleteMapping(t *testing.T) {
	mapped, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp"; s.PermissionModeMapping = tsACPCodexMapping() }))
	if err != nil {
		t.Fatal(err)
	}
	incomplete, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "codex-acp-incomplete"
		s.PermissionModeMapping = &PermissionModeMapping{
			AllowAll:        tsACPCodexMapping().AllowAll,
			UnsetAllowReads: true, UnsetAllowEdits: true,
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]harness.Harness{"mapped": mapped, "incomplete": incomplete} {
		if !harness.SupportsBuiltinToolApprovals(h) || harness.SupportsBuiltinToolFiltering(h) {
			t.Errorf("%s: approvals/filtering = %v/%v, want true/false", name, harness.SupportsBuiltinToolApprovals(h), harness.SupportsBuiltinToolFiltering(h))
		}
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > does not claim native filtering when approval mapping is complete
func TestTSACPHarnessDoesNotClaimNativeFilteringWhenApprovalMappingIsComplete(t *testing.T) {
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp"; s.PermissionModeMapping = tsACPCodexMapping() }))
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(t, "tok", nil)
	sandbox := newFakeSandbox(srv)
	_, err = h.DoStart(context.Background(), harness.StartOptions{
		SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: sandbox,
		BuiltinToolFiltering: &harness.BuiltinToolFiltering{Mode: "deny", ToolNames: []string{"bash"}},
	})
	if err == nil || !strings.Contains(err.Error(), "built-in tool filtering is not available") {
		t.Fatalf("error = %v", err)
	}
	sandbox.mu.Lock()
	defer sandbox.mu.Unlock()
	if len(sandbox.spawnCommands) != 0 || len(sandbox.runs) != 0 {
		t.Fatalf("a bridge was started: spawns %v runs %v", sandbox.spawnCommands, sandbox.runs)
	}
}

// tsACPFirstStart runs one prompt turn and returns the first start frame.
func tsACPFirstStart(t *testing.T, s Settings, mode harness.PermissionMode) map[string]any {
	t.Helper()
	var mu sync.Mutex
	var start map[string]any
	srv := newServer(t, "tok", func(turn *bridgetest.Turn, st map[string]any) {
		mu.Lock()
		if start == nil {
			start = st
		}
		mu.Unlock()
		turn.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "end_turn"},
			"totalUsage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 1}}})
	})
	h, err := CreateACP(s)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{
		SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: newFakeSandbox(srv), PermissionMode: mode,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	control, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Check permissions."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-control.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	return start
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > supports restrictive permission modes without a mapping
func TestTSACPHarnessSupportsRestrictivePermissionModesWithoutMapping(t *testing.T) {
	start := tsACPFirstStart(t, testSettings(func(s *Settings) { s.HarnessID = "grok-build-acp" }), harness.PermissionModeAllowReads)
	if start["type"] != "start" || start["permissionMode"] != "allow-reads" {
		t.Fatalf("start = %v", start)
	}
	if v, present := start["permissionModeMapping"]; present && v != nil {
		t.Fatalf("permissionModeMapping = %v, want unset", v)
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > transports explicit unsupported permission mode mappings
func TestTSACPHarnessTransportsExplicitUnsupportedPermissionModeMappings(t *testing.T) {
	start := tsACPFirstStart(t, testSettings(func(s *Settings) {
		s.HarnessID = "codex-acp"
		s.PermissionModeMapping = &PermissionModeMapping{AllowAll: &PermissionModeTarget{Type: "session-mode", ModeID: "agent-full-access"}}
	}), harness.PermissionModeAllowAll)
	m, _ := start["permissionModeMapping"].(map[string]any)
	if start["type"] != "start" || m == nil {
		t.Fatalf("start = %v", start)
	}
	if v, ok := m["allow-reads"]; !ok || v != nil {
		t.Errorf("allow-reads = %v (present %v), want null", v, ok)
	}
	if v, ok := m["allow-edits"]; !ok || v != nil {
		t.Errorf("allow-edits = %v (present %v), want null", v, ok)
	}
	all, _ := m["allow-all"].(map[string]any)
	if all["type"] != "session-mode" || all["modeId"] != "agent-full-access" {
		t.Errorf("allow-all = %v", m["allow-all"])
	}
}

// tsACPSessionWithFrameLog starts a session against a fake bridge that records
// the type of every frame it receives. The returned func destroys the session
// and returns the record once the bridge read the connection to its end, so a
// frame the host wrote is never missed because the bridge had not read it yet.
func tsACPSessionWithFrameLog(t *testing.T, id string) (harness.Session, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var frames []string
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey, OnFrame: func(ft string) {
		mu.Lock()
		frames = append(frames, ft)
		mu.Unlock()
	}})
	t.Cleanup(srv.Close)
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = id }))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: newFakeSandbox(srv)})
	if err != nil {
		t.Fatal(err)
	}
	return sess, func() []string {
		t.Helper()
		_ = sess.DoDestroy(context.Background())
		waitBridgeConnsEnded(t, srv)
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), frames...)
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > rejects an already-aborted turn without sending a start frame
// Go idiom: a cancelled context (its cause) replaces the AbortSignal reason.
func TestTSACPHarnessRejectsAlreadyAbortedTurnWithoutStartFrame(t *testing.T) {
	sess, frames := tsACPSessionWithFrameLog(t, "codex-acp")
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	abortError := errors.New("cancel before start")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(abortError)
	_, err := sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Do not start"), Emit: func(harness.StreamPart) {}})
	if err != abortError {
		t.Fatalf("error = %v, want the abort reason", err)
	}
	if got := frames(); !reflect.DeepEqual(got, []string{"destroy"}) {
		t.Fatalf("frames sent = %v, want none before destroy", got)
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > rejects standard ACP v1 manual compaction without sending a command
func TestTSACPHarnessRejectsManualCompactionWithoutSendingACommand(t *testing.T) {
	sess, frames := tsACPSessionWithFrameLog(t, "compact-acp")
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	for i := 0; i < 2; i++ {
		err := sess.DoCompact(context.Background(), "")
		if !harness.IsCapabilityUnsupportedError(err) || !strings.Contains(err.Error(), "ACP v1 does not define manual session compaction") {
			t.Fatalf("DoCompact #%d error = %v", i, err)
		}
	}
	if got := frames(); !reflect.DeepEqual(got, []string{"destroy"}) {
		t.Fatalf("frames sent = %v, want none before destroy", got)
	}
}
