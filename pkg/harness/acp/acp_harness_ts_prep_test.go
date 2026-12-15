package acp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
)

// tsACPSpawns returns the bridge commands the fake sandbox has spawned.
func tsACPSpawns(s *fakeSandbox) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.spawnCommands...)
}

func tsACPFreshSandbox(t *testing.T) *fakeSandbox {
	t.Helper()
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	return newFakeSandbox(srv)
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > awaits sandbox preparation after authentication files and before bridge startup
// Go idiom: the fake sandbox's $HOME is /home/vercel-sandbox, so the auth file is asserted by its relative suffix; the TS markBridgeStarting mock has no Go twin (the spawn count is the observable).
func TestTSACPHarnessAwaitsSandboxPreparationBeforeBridgeStartup(t *testing.T) {
	sandbox := tsACPFreshSandbox(t)
	release := make(chan struct{})
	called := make(chan PrepareSandboxOptions, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "prepared-acp"
		s.AuthenticationFiles = func(map[string]string, map[string]string, bool) []AuthenticationFile {
			return []AuthenticationFile{{Path: ".agent/auth.json", Content: "private-auth"}}
		}
		s.PrepareSandbox = func(_ context.Context, o PrepareSandboxOptions) error {
			called <- o
			<-release
			return nil
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		sess harness.Session
		err  error
	}
	done := make(chan result, 1)
	go func() {
		sess, err := h.DoStart(ctx, harness.StartOptions{SessionID: "session-prepared", SandboxSession: sandbox, SessionWorkDir: "/workspace/user-project"})
		done <- result{sess, err}
	}()
	var opts PrepareSandboxOptions
	select {
	case opts = <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("PrepareSandbox was not called")
	}
	if opts.WorkDir != "/workspace/user-project" || opts.Sandbox == nil {
		t.Fatalf("options = %+v", opts)
	}
	sandbox.mu.Lock()
	wrote := false
	for path, content := range sandbox.files {
		if strings.HasSuffix(path, "/.agent/auth.json") && content == "private-auth" {
			wrote = true
		}
	}
	sandbox.mu.Unlock()
	if !wrote {
		t.Fatalf("the authentication file was not written before preparation: %v", sandbox.files)
	}
	if got := tsACPSpawns(sandbox); len(got) != 0 {
		t.Fatalf("spawns during preparation = %v", got)
	}
	close(release)
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := tsACPSpawns(sandbox); len(got) != 1 {
		t.Fatalf("spawns after preparation = %v, want 1", got)
	}
	_ = r.sess.DoDestroy(context.Background())
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > does not start a bridge when sandbox preparation fails through %s
// Go idiom: a Go callback has one failure channel (the returned error); TS's synchronous throw and rejected promise both map to it.
func TestTSACPHarnessDoesNotStartBridgeWhenPreparationFails(t *testing.T) {
	sandbox := tsACPFreshSandbox(t)
	failure := errors.New("Preparation failed.")
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "prepared-acp"
		s.PrepareSandbox = func(context.Context, PrepareSandboxOptions) error { return failure }
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-prepared", SandboxSession: sandbox, SessionWorkDir: "/workspace/user-project"})
	if err != failure { //nolint:errorlint // TS rejects with the failure itself
		t.Fatalf("error = %v, want the preparation failure", err)
	}
	if got := tsACPSpawns(sandbox); len(got) != 0 {
		t.Fatalf("spawns = %v", got)
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > does not start a bridge when startup is cancelled %s preparation
// Go idiom: a context cancelled with a cause replaces the AbortSignal reason.
func TestTSACPHarnessDoesNotStartBridgeWhenStartupIsCancelled(t *testing.T) {
	for _, timing := range []string{"before", "during"} {
		t.Run(timing, func(t *testing.T) {
			sandbox := tsACPFreshSandbox(t)
			failure := errors.New("Cancelled startup.")
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			var mu sync.Mutex
			calls := 0
			if timing == "before" {
				cancel(failure)
			}
			h, err := CreateACP(testSettings(func(s *Settings) {
				s.HarnessID = "prepared-acp"
				s.PrepareSandbox = func(context.Context, PrepareSandboxOptions) error {
					mu.Lock()
					calls++
					mu.Unlock()
					cancel(failure)
					return nil
				}
			}))
			if err != nil {
				t.Fatal(err)
			}
			_, err = h.DoStart(ctx, harness.StartOptions{SessionID: "session-prepared", SandboxSession: sandbox, SessionWorkDir: "/workspace/user-project"})
			if err != failure { //nolint:errorlint // TS rejects with the abort reason itself
				t.Fatalf("error = %v, want the abort reason", err)
			}
			want := 1
			if timing == "before" {
				want = 0
			}
			mu.Lock()
			defer mu.Unlock()
			if calls != want {
				t.Fatalf("PrepareSandbox calls = %d, want %d", calls, want)
			}
			if got := tsACPSpawns(sandbox); len(got) != 0 {
				t.Fatalf("spawns = %v", got)
			}
		})
	}
}

// tsACPFirstStartWith runs one prompt turn with the given turn settings and returns the first start frame.
func tsACPFirstStartWith(t *testing.T, s Settings, turn harness.TurnSettings) map[string]any {
	t.Helper()
	var mu sync.Mutex
	var start map[string]any
	srv := newServer(t, "tok", func(tn *bridgetest.Turn, st map[string]any) {
		mu.Lock()
		if start == nil {
			start = st
		}
		mu.Unlock()
		tn.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "end_turn"},
			"totalUsage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 1}}})
	})
	h, err := CreateACP(s)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: newFakeSandbox(srv)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	control, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{TurnSettings: turn, Prompt: harness.TextPrompt("Hello"), Emit: func(harness.StreamPart) {}})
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

func TestTSACPHarnessModelMappingInStartFrame(t *testing.T) {
	for _, tc := range []struct{ name, model string }{
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > maps the HarnessAgent model into per-turn session settings
		{"with model", "agent-model"},
		// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > sends the model mapping without a model so the bridge can report the agent default
		{"without model", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := tsACPFirstStartWith(t, testSettings(func(s *Settings) {
				s.HarnessID = "model-mapping-acp"
				s.ModelMapping = ModelMapping{Type: ModelMappingSessionConfigOption, Path: "model"}
			}), harness.TurnSettings{Model: tc.model})
			mm, _ := start["modelMapping"].(map[string]any)
			if start["type"] != "start" || mm["type"] != "session-config-option" || mm["path"] != "model" {
				t.Fatalf("start = %v", start)
			}
			model, has := start["model"]
			if tc.model != "" && model != tc.model {
				t.Fatalf("model = %v, want %q", model, tc.model)
			}
			if tc.model == "" && has {
				t.Fatalf("model = %v, want the property absent", model)
			}
		})
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > serializes built-in matching fields and input schemas across the bridge
func TestTSACPHarnessSerializesBuiltinMatchingFieldsAndSchemas(t *testing.T) {
	tool := harness.BuiltinTool{NativeName: "shell", ToolUseKind: harness.BuiltinToolUseKindBash}
	tool.Title = "Terminal"
	tool.Name = "bash"
	tool.Description = "Execute a command"
	tool.Parameters = map[string]any{
		"$schema": "http://json-schema.org/draft-07/schema#", "type": "object", "additionalProperties": false,
		"properties": map[string]any{"command": map[string]any{"type": "string"}}, "required": []any{"command"},
	}
	b, err := json.Marshal(serializeBuiltinTools(map[string]harness.BuiltinTool{"bash": tool}))
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"inputSchema":{"$schema":"http://json-schema.org/draft-07/schema#","additionalProperties":false,"properties":{"command":{"type":"string"}},"required":["command"],"type":"object"},"nativeName":"shell","title":"Terminal","toolName":"bash","toolUseKind":"bash"}]`
	var gotV, wantV any
	if err := json.Unmarshal(b, &gotV); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(want), &wantV)
	if !reflect.DeepEqual(gotV, wantV) {
		t.Fatalf("serialized = %s\nwant       %s", b, want)
	}
	if strings.Contains(string(b), "Execute a command") {
		t.Fatalf("the description reached the bridge: %s", b)
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > caches bootstrap per factory without sharing configuration globally
// Go idiom: identity (`toBe`) is pointer identity of the returned *Bootstrap.
func TestTSACPHarnessCachesBootstrapPerFactory(t *testing.T) {
	first, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "first-acp" }))
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "second-acp" }))
	if err != nil {
		t.Fatal(err)
	}
	fb, err1 := first.(harness.BootstrapProvider).GetBootstrap(context.Background())
	sb, err2 := second.(harness.BootstrapProvider).GetBootstrap(context.Background())
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	fb2, _ := first.(harness.BootstrapProvider).GetBootstrap(context.Background())
	sb2, _ := second.(harness.BootstrapProvider).GetBootstrap(context.Background())
	if fb2 != fb || sb2 != sb || fb == sb {
		t.Fatalf("identity: first %p/%p second %p/%p", fb, fb2, sb, sb2)
	}
	if fb.BootstrapDir != ".harness-bootstrap/first-acp" || sb.BootstrapDir != ".harness-bootstrap/second-acp" {
		t.Fatalf("dirs = %q, %q", fb.BootstrapDir, sb.BootstrapDir)
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > sends the $permissionMode mapping to the ACP bridge
func TestTSACPHarnessSendsPermissionModeMappingToBridge(t *testing.T) {
	want := map[string]any{
		"allow-reads": map[string]any{"type": "session-mode", "modeId": "read-only"},
		"allow-edits": map[string]any{"type": "session-mode", "modeId": "agent"},
		"allow-all":   map[string]any{"type": "session-mode", "modeId": "agent-full-access"},
	}
	for _, mode := range []harness.PermissionMode{harness.PermissionModeAllowReads, harness.PermissionModeAllowEdits, harness.PermissionModeAllowAll} {
		t.Run(string(mode), func(t *testing.T) {
			start := tsACPFirstStart(t, testSettings(func(s *Settings) {
				s.HarnessID = "codex-acp"
				s.PermissionModeMapping = tsACPCodexMapping()
			}), mode)
			if start["type"] != "start" || start["permissionMode"] != string(mode) || !reflect.DeepEqual(start["permissionModeMapping"], want) {
				t.Fatalf("start = %v", start)
			}
		})
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > sends the exact host tool catalog and submits a continued client result
func TestTSACPHarnessSendsExactHostToolCatalogAndSubmitsContinuedClientResult(t *testing.T) {
	var mu sync.Mutex
	var starts []map[string]any
	var results []map[string]any
	turnCh := make(chan *bridgetest.Turn, 1)
	srv := bridgetest.NewServer(bridgetest.Options{
		PublicKey: bridgeauthkeys.Testing().PublicKey,
		OnStart: func(turn *bridgetest.Turn, st map[string]any) {
			mu.Lock()
			starts = append(starts, st)
			mu.Unlock()
			turnCh <- turn
		},
		OnToolResult: func(f map[string]any) { mu.Lock(); results = append(results, f); mu.Unlock() },
	})
	t.Cleanup(srv.Close)
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp" }))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: newFakeSandbox(srv)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	recursiveSchema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"node": map[string]any{"$ref": "#/$defs/node"}},
		"$defs": map[string]any{"node": map[string]any{
			"type": "object", "properties": map[string]any{"children": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/node"}}},
		}},
	}
	initial, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Tools: []harness.ToolSpec{{Name: "client_tree", Description: "Inspect a recursive tree.", InputSchema: recursiveSchema}}},
		Prompt:       harness.TextPrompt("Use the client tool."), Emit: func(harness.StreamPart) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	var turn *bridgetest.Turn
	select {
	case turn = <-turnCh:
	case <-time.After(5 * time.Second):
		t.Fatal("no start frame")
	}
	mu.Lock()
	wantTools := []any{map[string]any{"name": "client_tree", "description": "Inspect a recursive tree.", "inputSchema": recursiveSchema}}
	if len(starts) != 1 || starts[0]["type"] != "start" || !reflect.DeepEqual(starts[0]["tools"], wantTools) {
		t.Fatalf("start frames = %v", starts)
	}
	mu.Unlock()
	continued, err := sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	if err := continued.SubmitToolResult(context.Background(), harness.ToolResultSubmission{ToolCallID: "client-call-1", Output: map[string]any{"accepted": true}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(results)
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	want := map[string]any{"type": "tool-result", "toolCallId": "client-call-1", "output": map[string]any{"accepted": true}}
	if len(results) != 1 || !reflect.DeepEqual(results[0], want) {
		t.Fatalf("tool-result frames = %v, want [%v]", results, want)
	}
	mu.Unlock()
	turn.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "end_turn"}, "totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}})
	for _, c := range []harness.PromptControl{initial, continued} {
		select {
		case <-c.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("a control did not settle")
		}
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > sends changed, removed, and unchanged catalogs on consecutive turns
// The TS expectation is the `tools` of each start frame: weather, then time, then time again (unchanged catalogs are resent).
func TestTSACPHarnessSendsCatalogsOnConsecutiveTurns(t *testing.T) {
	var mu sync.Mutex
	var tools []any
	srv := newServer(t, "tok", func(turn *bridgetest.Turn, st map[string]any) {
		mu.Lock()
		tools = append(tools, st["tools"])
		mu.Unlock()
		turn.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "end_turn"}, "totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}})
	})
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp" }))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: newFakeSandbox(srv)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	spec := func(name, desc string) []harness.ToolSpec {
		return []harness.ToolSpec{{Name: name, Description: desc, InputSchema: map[string]any{"type": "object"}}}
	}
	for _, turn := range []struct {
		prompt string
		tools  []harness.ToolSpec
	}{{"Use weather.", spec("weather", "Read weather.")}, {"Use time.", spec("time", "Read time.")}, {"Use time again.", spec("time", "Read time.")}} {
		c, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{TurnSettings: harness.TurnSettings{Tools: turn.tools}, Prompt: harness.TextPrompt(turn.prompt), Emit: func(harness.StreamPart) {}})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-c.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("turn did not finish")
		}
	}
	entry := func(name, desc string) any {
		return []any{map[string]any{"name": name, "description": desc, "inputSchema": map[string]any{"type": "object"}}}
	}
	want := []any{entry("weather", "Read weather."), entry("time", "Read time."), entry("time", "Read time.")}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(tools, want) {
		t.Fatalf("start tools = %v\nwant %v", tools, want)
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > submits a host approval decision to the pending ACP turn
func TestTSACPHarnessSubmitsHostApprovalDecisionToPendingTurn(t *testing.T) {
	var mu sync.Mutex
	var approvals []map[string]any
	turnCh := make(chan *bridgetest.Turn, 1)
	srv := bridgetest.NewServer(bridgetest.Options{
		PublicKey:      bridgeauthkeys.Testing().PublicKey,
		OnStart:        func(turn *bridgetest.Turn, _ map[string]any) { turnCh <- turn },
		OnToolApproval: func(f map[string]any) { mu.Lock(); approvals = append(approvals, f); mu.Unlock() },
	})
	t.Cleanup(srv.Close)
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "codex-acp"
		s.PermissionModeMapping = tsACPCodexMapping()
	}))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: newFakeSandbox(srv), PermissionMode: harness.PermissionModeAllowEdits})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.DoDestroy(context.Background()) }()
	initial, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Run a native command."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	var turn *bridgetest.Turn
	select {
	case turn = <-turnCh:
	case <-time.After(5 * time.Second):
		t.Fatal("no start frame")
	}
	continued, err := sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	submitter, ok := continued.(harness.ToolApprovalSubmitter)
	if !ok {
		t.Fatal("the continued control does not accept approvals")
	}
	if err := submitter.SubmitToolApproval(context.Background(), harness.ToolApprovalSubmission{ApprovalID: "approval-1", Approved: false, Reason: "Not allowed"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(approvals)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	want := map[string]any{"type": "tool-approval-response", "approvalId": "approval-1", "approved": false, "reason": "Not allowed"}
	if len(approvals) != 1 || !reflect.DeepEqual(approvals[0], want) {
		t.Fatalf("approval frames = %v, want [%v]", approvals, want)
	}
	mu.Unlock()
	turn.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "end_turn"}, "totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}})
	for _, c := range []harness.PromptControl{initial, continued} {
		select {
		case <-c.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("a control did not settle")
		}
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > rejects lifecycle state with a legacy bridge token
// Go idiom: the zod schema's safeValidateTypes is LifecycleStateValidator.ValidateLifecycleStateData.
func TestTSACPHarnessRejectsLifecycleStateWithLegacyBridgeToken(t *testing.T) {
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp" }))
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"agentIdentity":"agent","bridge":{"port":4319,"token":"legacy-token","lastSeenEventId":0}}`)
	if err := h.(harness.LifecycleStateValidator).ValidateLifecycleStateData(data); err == nil {
		t.Fatal("a lifecycle state with a legacy bridge token validated")
	}
}

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > uses the supplied sandbox and workdir while separating bridge and direct provider auth
// Go idiom: the fake sandbox's $HOME is /home/vercel-sandbox (TS: /home/agent); the TS `stop` spy is the fake's Stop, which never records a call, so the framework sandbox cannot be stopped by the harness through DoDestroy without the idempotency test covering it.
func TestTSACPHarnessUsesSuppliedSandboxAndWorkdirSeparatingBridgeAndDirectAuth(t *testing.T) {
	t.Setenv("CODEX_API_KEY", "test-key")
	sandbox := tsACPFreshSandbox(t)
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "codex-acp"
		s.Executable = "codex-acp"
		s.Args = []string{"--example"}
		s.ForwardEnv = []string{"CODEX_API_KEY"}
		s.Auth = harness.Authentication{Mode: harness.AuthModeDirect}
		s.Authentication = &Authentication{MethodID: "api-key"}
		s.ProviderAuthentication = &ProviderAuthentication{GatewayEnv: map[string]any{}}
	}))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SandboxSession: sandbox, SessionWorkDir: "/workspace/user-project"})
	if err != nil {
		t.Fatal(err)
	}
	sandbox.mu.Lock()
	runs := append([]string(nil), sandbox.runs...)
	spawns := append([]string(nil), sandbox.spawnCommands...)
	envs := append([]map[string]string(nil), sandbox.spawnEnvs...)
	sandbox.mu.Unlock()
	if len(runs) < 2 || len(spawns) != 1 {
		t.Fatalf("runs %q spawns %q", runs, spawns)
	}
	const home = "/home/vercel-sandbox"
	if runs[0] != `printf "%s" "$HOME"` {
		t.Errorf("runs[0] = %q", runs[0])
	}
	if want := "mkdir -p '/workspace/user-project' '" + home + "/.ai-sdk-harness/.agent-runs/session-1/bridge'"; runs[1] != want {
		t.Errorf("runs[1] = %q, want %q", runs[1], want)
	}
	if strings.Contains(runs[1], "'/workspace/user-project/.ai-sdk") {
		t.Errorf("runs[1] puts harness state under the user's project: %q", runs[1])
	}
	if !strings.Contains(spawns[0], "--workdir '/workspace/user-project'") ||
		!strings.Contains(spawns[0], "node '"+home+"/.ai-sdk-harness/.harness-bootstrap/codex-acp/bridge.mjs'") {
		t.Errorf("spawn command = %q", spawns[0])
	}
	var cfg struct {
		Agent struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"agent"`
	}
	if err := json.Unmarshal([]byte(envs[0][BridgeConfigurationEnv]), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Agent.Command != home+"/.ai-sdk-harness/.harness-bootstrap/codex-acp/node_modules/.bin/codex-acp" || !reflect.DeepEqual(cfg.Agent.Args, []string{"--example"}) {
		t.Errorf("agent = %+v", cfg.Agent)
	}
	env := envs[0]
	if env["CODEX_API_KEY"] != "test-key" || !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(env["BRIDGE_AUTH_PUBLIC_KEY"]) {
		t.Errorf("env = %v", env)
	}
	if _, has := env["BRIDGE_CHANNEL_TOKEN"]; has {
		t.Error("BRIDGE_CHANNEL_TOKEN present")
	}
	if _, has := env["AI_SDK_ACP_GATEWAY_API_KEY"]; has {
		t.Error("AI_SDK_ACP_GATEWAY_API_KEY present")
	}
	if env["AI_SDK_ACP_CLIENT_APP_NAME"] != "ai-sdk-harness-acp" || env["AI_SDK_ACP_CLIENT_APP_VERSION"] != Version {
		t.Errorf("client app env = %q %q", env["AI_SDK_ACP_CLIENT_APP_NAME"], env["AI_SDK_ACP_CLIENT_APP_VERSION"])
	}
	if err := sess.DoDestroy(context.Background()); err != nil {
		t.Fatal(err)
	}
}
