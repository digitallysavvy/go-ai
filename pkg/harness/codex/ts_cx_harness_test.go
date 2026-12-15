package codex_test

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/codex"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > falls back to the default model, overridden by the per-turn model
func TestTSCXDefaultModelOverriddenByPerTurnModel(t *testing.T) {
	starts := make(chan map[string]any, 4)
	_, sess := startedHarness(t, codex.Settings{}, func(turn *bridgetest.Turn, start map[string]any) {
		starts <- start
		turn.Emit(finishFrame())
	})
	for _, c := range []struct{ turnModel, want string }{{"", "gpt-5.5"}, {"agent-model", "agent-model"}} {
		control, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
			TurnSettings: harness.TurnSettings{Model: c.turnModel},
			Prompt:       harness.TextPrompt("Hello"), Emit: func(harness.StreamPart) {},
		})
		if err != nil {
			t.Fatal(err)
		}
		start, _ := testwait.Recv(t, starts)
		testwait.Recv(t, control.Done())
		if start["model"] != c.want {
			t.Fatalf("start model = %v, want %q", start["model"], c.want)
		}
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > forwards inline image content to the bridge
func TestTSCXForwardsInlineImageContent(t *testing.T) {
	prompt, err := promptStart(t, harness.Prompt{Message: &types.Message{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "What is in this image?"},
		types.ImageContent{Image: mustB64(t, tinyPNG), MimeType: "image/png"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"type": "text", "text": "What is in this image?"},
		map[string]any{"type": "image", "mediaType": "image/png", "data": tinyPNG},
	}
	if !reflect.DeepEqual(prompt, want) {
		t.Fatalf("prompt = %#v, want %#v", prompt, want)
	}
}

// cxStartFrame starts a session with the given settings and start options on
// a fresh bridgetest server, runs one prompt turn and returns the start frame
// the bridge received.
func cxStartFrame(t *testing.T, settings codex.Settings, opts harness.StartOptions, prompt string) map[string]any {
	t.Helper()
	got := make(chan map[string]any, 1)
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey, OnStart: func(turn *bridgetest.Turn, start map[string]any) {
		got <- start
		turn.Emit(finishFrame())
	}})
	t.Cleanup(srv.Close)
	sandbox := newTestSandbox(srv)
	wireSpawn(sandbox)
	settings.StartupTimeout = 2 * time.Second
	opts.SandboxSession = sandbox
	if opts.SessionID == "" {
		opts.SessionID = "s1"
	}
	if opts.SessionWorkDir == "" {
		opts.SessionWorkDir = "/workdir"
	}
	sess, err := codex.New(settings).DoStart(context.Background(), opts)
	if err != nil {
		t.Fatalf("DoStart: %v", err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	control, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt(prompt), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatalf("DoPromptTurn: %v", err)
	}
	start, _ := testwait.Recv(t, got)
	testwait.Recv(t, control.Done())
	return start
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > sends configured MCP servers to the bridge
func TestTSCXSendsConfiguredMCPServers(t *testing.T) {
	mcp := map[string]any{"context7": map[string]any{"url": "https://mcp.context7.com/mcp"}}
	start := cxStartFrame(t, codex.Settings{MCPServers: mcp}, harness.StartOptions{}, "Use Context7.")
	if !reflect.DeepEqual(start["mcpServers"], mcp) {
		t.Fatalf("start.mcpServers = %#v, want %#v", start["mcpServers"], mcp)
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > sends configured Codex config to the bridge
func TestTSCXSendsConfiguredCodexConfig(t *testing.T) {
	cfg := map[string]any{"model_verbosity": "low", "features": map[string]any{"multi_agent": false}}
	start := cxStartFrame(t, codex.Settings{CodexConfig: cfg}, harness.StartOptions{}, "Be concise.")
	if !reflect.DeepEqual(start["codexConfig"], cfg) {
		t.Fatalf("start.codexConfig = %#v, want %#v", start["codexConfig"], cfg)
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > passes headers to the bridge for Gateway and direct auth
func TestTSCXPassesHeadersForGatewayAndDirectAuth(t *testing.T) {
	for _, c := range []struct {
		name string
		env  map[string]string
		id   string
	}{
		{"gateway", map[string]string{"AI_GATEWAY_API_KEY": "gateway-key"}, "gateway"},
		{"direct", map[string]string{"OPENAI_API_KEY": "openai-key"}, "direct"},
	} {
		t.Run(c.name, func(t *testing.T) {
			start := cxStartFrame(t, codex.Settings{Auth: harness.AuthEnvironment(c.env)},
				harness.StartOptions{SessionID: c.id, SessionWorkDir: "/workdir/codex-" + c.id, Headers: map[string]string{"x-tenant": "acme"}}, "Hello")
			if !reflect.DeepEqual(start["headers"], map[string]any{"x-tenant": "acme"}) {
				t.Fatalf("start.headers = %#v, want {x-tenant: acme}", start["headers"])
			}
		})
	}
}

// cxRecSandbox records the commands run, spawned and written, like the TS
// fakeNetworkSandboxSessionForStartupSuccess lists.
type cxRecSandbox struct {
	*testSandbox
	mu     sync.Mutex
	record []string // every command, spawn environment and written file, as text
	envs   []map[string]string
	trans  [][]harness.RequestTransformation
}

func (s *cxRecSandbox) note(parts ...string) {
	s.mu.Lock()
	s.record = append(s.record, strings.Join(parts, "\x00"))
	s.mu.Unlock()
}

func (s *cxRecSandbox) Run(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.note(o.Command)
	return s.testSandbox.Run(ctx, o)
}

func (s *cxRecSandbox) WriteTextFile(ctx context.Context, o providerutils.SandboxWriteTextFileOptions) error {
	s.note(o.Path, o.Content)
	return s.testSandbox.WriteTextFile(ctx, o)
}

func (s *cxRecSandbox) Restricted() providerutils.SandboxSession { return s }

func (s *cxRecSandbox) everything() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.record, "\n")
}

func newCXRecSandbox(srv *bridgetest.Server) *cxRecSandbox {
	ts := newTestSandbox(srv)
	rec := &cxRecSandbox{testSandbox: ts}
	ts.SetSpawn(func(_ context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
		envs := make([]string, 0, len(o.Env))
		for k, v := range o.Env {
			envs = append(envs, k+"="+v)
		}
		sort.Strings(envs)
		rec.mu.Lock()
		rec.envs = append(rec.envs, o.Env)
		rec.mu.Unlock()
		rec.note(append([]string{o.Command}, envs...)...)
		atomic.AddInt32(&ts.spawnCount, 1)
		proc := bridgetest.NewProcess()
		proc.WriteStdout("{\"type\":\"bridge-ready\",\"port\":4319}\n")
		go func() { time.Sleep(50 * time.Millisecond); proc.Exit(0) }()
		return proc, nil
	})
	return rec
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > keeps the bridge private key on the host and reuses it when attaching
func TestTSCXKeepsBridgePrivateKeyOnHost(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	sandbox := newCXRecSandbox(srv)
	reconnect := bridge.ReconnectOptions{MaxElapsed: 120 * time.Second, InitialDelay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}
	h := codex.New(codex.Settings{Reconnect: reconnect, KeepAlive: 100 * time.Millisecond, StartupTimeout: 2 * time.Second})
	opts := harness.StartOptions{SessionID: "s1", SandboxSession: sandbox, SessionWorkDir: "/workdir/codex-s1"}
	session, err := h.DoStart(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	resume, err := session.DoDetach(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Bridge map[string]any `json:"bridge"`
	}
	if err := json.Unmarshal(resume.Data, &data); err != nil {
		t.Fatal(err)
	}
	privateKey, _ := data.Bridge["privateKey"].(string)
	if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(privateKey) {
		t.Fatalf("privateKey = %q", privateKey)
	}
	if _, has := data.Bridge["token"]; has {
		t.Fatal("the resume state carries a bridge token")
	}
	if strings.Contains(sandbox.everything(), privateKey) {
		t.Fatal("the private key reached the sandbox (a command, environment or file)")
	}
	opts.ResumeFrom = resume
	attached, err := h.DoStart(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = attached.DoDestroy(context.Background()) })
	for name, s := range map[string]harness.Session{"fresh": session, "attached": attached} {
		if got := codex.TSCXChannelReconnect(s); got != reconnect {
			t.Errorf("%s channel reconnect = %+v, want %+v", name, got, reconnect)
		}
		if got := codex.Port2toolsChannelKeepAlive(s); got != 100*time.Millisecond {
			t.Errorf("%s channel keepalive = %v, want 100ms", name, got)
		}
	}
	again, err := attached.DoDetach(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var data2 struct {
		Bridge map[string]any `json:"bridge"`
	}
	if err := json.Unmarshal(again.Data, &data2); err != nil || data2.Bridge["privateKey"] != privateKey {
		t.Fatalf("the attached session's resume state = %s, want the same private key", again.Data)
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > passes port endpoint headers to fresh and attached WebSocket connections
func TestTSCXPassesPortEndpointHeaders(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	sandbox := newTestSandbox(srv)
	wireSpawn(sandbox)
	sandbox.endpoint = harness.PortEndpoint{URL: srv.URL() + "?existing=value", Headers: map[string]string{"E2B-Traffic-Access-Token": "traffic-token"}}
	h := codex.New(codex.Settings{StartupTimeout: 2 * time.Second})
	opts := harness.StartOptions{SessionID: "s1", SandboxSession: sandbox, SessionWorkDir: "/workdir/codex-s1"}
	session, err := h.DoStart(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.ResumeFrom, err = session.DoDetach(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	attached, err := h.DoStart(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	conns := srv.Conns()
	if len(conns) != 2 {
		t.Fatalf("connections = %d, want 2 (fresh and attached)", len(conns))
	}
	for i, c := range conns {
		if got := c.Header.Values("E2B-Traffic-Access-Token"); !reflect.DeepEqual(got, []string{"traffic-token"}) {
			t.Errorf("connection %d header = %v, want traffic-token", i+1, got)
		}
		if !strings.Contains(c.URL, "existing=value") || strings.Contains(c.URL, "agent_bridge_token") {
			t.Errorf("connection %d url = %q", i+1, c.URL)
		}
	}
	if _, err := attached.DoDetach(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > waits for Codex to accept steering and rejects messages after the turn finishes
func TestTSCXSteeringWaitsForAcceptanceAndRejectsAfterFinish(t *testing.T) {
	type userMessage struct{ id, text string }
	got := make(chan userMessage, 2)
	var turn *bridgetest.Turn
	started := make(chan struct{})
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey,
		OnStart:       func(tr *bridgetest.Turn, _ map[string]any) { turn = tr; close(started) },
		OnUserMessage: func(id, text string) (bool, string) { got <- userMessage{id, text}; return true, "" }})
	t.Cleanup(srv.Close)
	sandbox := newTestSandbox(srv)
	wireSpawn(sandbox)
	session, err := codex.New(codex.Settings{StartupTimeout: 2 * time.Second}).DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SandboxSession: sandbox, SessionWorkDir: "/workdir/codex-s1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.DoDestroy(context.Background()) })
	control, err := session.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Weather in Paris?"), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	testwait.Recv(t, started)
	submitter, ok := control.(harness.UserMessageSubmitter)
	if !ok {
		t.Fatal("the control does not accept user messages")
	}
	if err := submitter.SubmitUserMessage(context.Background(), "Actually, Paris, Texas."); err != nil {
		t.Fatalf("SubmitUserMessage: %v", err)
	}
	msg, _ := testwait.Recv(t, got)
	if msg.id == "" || msg.text != "Actually, Paris, Texas." {
		t.Fatalf("user message frame = %+v", msg)
	}
	turn.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}})
	testwait.Recv(t, control.Done())
	err = submitter.SubmitUserMessage(context.Background(), "Too late.")
	if err == nil || !strings.Contains(err.Error(), "no longer accepting user messages") {
		t.Fatalf("late SubmitUserMessage error = %v, want 'no longer accepting user messages'", err)
	}
}

// TS pins the client app version to 0.0.0-test by build mock; Go reports its
// real version, so only the product prefix is asserted for
// AI_SDK_HARNESS_CLIENT_APP.
// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > quotes dynamic startup paths in shell commands
func TestTSCXQuotesDynamicStartupPaths(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	sandbox := newCXRecSandbox(srv)
	session, err := codex.New(codex.Settings{StartupTimeout: 2 * time.Second}).DoStart(context.Background(), harness.StartOptions{
		SessionID: "s1; env > /tmp/leak #", SandboxSession: sandbox,
		SessionWorkDir: "/vercel/sandbox/codex-s1; env > /tmp/workdir-leak #",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.DoDestroy(context.Background()) })
	stateDir := "/home/agent/.ai-sdk-harness/.agent-runs/s1%3B%20env%20%3E%20%2Ftmp%2Fleak%20%23"
	wantMkdir := "mkdir -p '/vercel/sandbox/codex-s1; env > /tmp/workdir-leak #' '" + stateDir + "/bridge'"
	wantSpawn := "node '/home/agent/.ai-sdk-harness/.harness-bootstrap/codex/bridge.mjs' --workdir '/vercel/sandbox/codex-s1; env > /tmp/workdir-leak #' --bridge-state-dir '" + stateDir + "/bridge'"
	sandbox.mu.Lock()
	records := append([]string(nil), sandbox.record...)
	sandbox.mu.Unlock()
	var mkdirs, spawns [][]string
	for _, r := range records {
		parts := strings.Split(r, "\x00")
		switch {
		case parts[0] == wantMkdir:
			mkdirs = append(mkdirs, parts)
		case strings.HasPrefix(parts[0], "node "):
			spawns = append(spawns, parts)
		}
	}
	if len(mkdirs) == 0 {
		t.Fatalf("no run equals %q in %q", wantMkdir, records)
	}
	if len(spawns) != 1 || spawns[0][0] != wantSpawn {
		t.Fatalf("spawns = %q, want exactly [%q]", spawns, wantSpawn)
	}
	env := strings.Join(spawns[0][1:], "\n")
	if !regexp.MustCompile(`(?m)^AI_SDK_HARNESS_CLIENT_APP=ai-sdk-harness-codex/\S+$`).MatchString(env) ||
		!regexp.MustCompile(`(?m)^BRIDGE_AUTH_PUBLIC_KEY=[A-Za-z0-9_-]{43}$`).MatchString(env) ||
		strings.Contains(env, "BRIDGE_CHANNEL_TOKEN") {
		t.Fatalf("spawn environment = %q", env)
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > uses a basic sandbox session with explicit bridge settings
func TestTSCXUsesBasicSandboxSessionWithExplicitBridgeSettings(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	rec := newCXRecSandbox(srv)
	endpoint := harness.PortEndpoint{URL: srv.URL(), Headers: map[string]string{"authorization": "endpoint-token"}}
	session, err := codex.New(codex.Settings{Port: 4319, PortEndpoint: &endpoint, StartupTimeout: 2 * time.Second}).DoStart(context.Background(), harness.StartOptions{
		SessionID: "s1", SandboxSession: basicSandbox{rec}, SessionWorkDir: "/vercel/sandbox/codex-s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.everything(), `printf "%s" "$HOME"`) {
		t.Fatalf("the sandbox HOME was never resolved: %q", rec.everything())
	}
	conns := srv.Conns()
	if len(conns) == 0 || conns[len(conns)-1].Header.Get("authorization") != "endpoint-token" {
		t.Fatalf("connections = %+v, want the last one to carry the endpoint headers", conns)
	}
	resume, err := session.DoDetach(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(resume.Data, &data); err != nil {
		t.Fatal(err)
	}
	bridgeData, _ := data["bridge"].(map[string]any)
	if len(data) != 1 || len(bridgeData) != 3 || bridgeData["port"] != float64(4319) || bridgeData["lastSeenEventId"] != float64(0) {
		t.Fatalf("resume data = %s", resume.Data)
	}
	if key, _ := bridgeData["privateKey"].(string); key == "" {
		t.Fatalf("resume data has no privateKey: %s", resume.Data)
	}
}

// cxAdderSandbox additionally accepts request transformations.
type cxAdderSandbox struct{ *cxRecSandbox }

func (s cxAdderSandbox) Restricted() providerutils.SandboxSession { return s }
func (s cxAdderSandbox) AddRequestTransformations(_ context.Context, t []harness.RequestTransformation) error {
	s.mu.Lock()
	s.trans = append(s.trans, t)
	s.mu.Unlock()
	return nil
}

func cxTransformationJSON(host, sandboxCredential, hostCredential string) string {
	return `[[{"match":{"host":"` + host + `","path":{"startsWith":"/v1"},"headers":[{"key":{"exact":"Authorization"},"value":{"exact":"Bearer ` +
		sandboxCredential + `"}}]},"transform":{"headers":{"Authorization":"Bearer ` + hostCredential + `"}}}]]`
}

var cxPlaceholder = regexp.MustCompile(`^aisdkhc_[A-Za-z0-9_-]{43}$`)

func cxStartWith(t *testing.T, settings codex.Settings, sandbox harness.NetworkSandboxSession, opts harness.StartOptions) harness.Session {
	t.Helper()
	settings.StartupTimeout = 2 * time.Second
	opts.SandboxSession = sandbox
	if opts.SessionID == "" {
		opts.SessionID = "s1"
	}
	if opts.SessionWorkDir == "" {
		opts.SessionWorkDir = "/vercel/sandbox/codex-s1"
	}
	session, err := codex.New(settings).DoStart(context.Background(), opts)
	if err != nil {
		t.Fatalf("DoStart: %v", err)
	}
	t.Cleanup(func() { _ = session.DoDestroy(context.Background()) })
	return session
}

func cxJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > brokers credentials when the sandbox supports additive request transformations
func TestTSCXBrokersCredentialsWithAdditiveTransformations(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	sandbox := cxAdderSandbox{newCXRecSandbox(srv)}
	var forwarded []harness.CredentialForwardingOptions
	cxStartWith(t, codex.Settings{
		Auth: harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "openai-secret", "OPENAI_BASE_URL": "https://openai.example/v1"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			forwarded = append(forwarded, o)
			return "ephemeral-" + o.EnvironmentVariableName, nil
		},
	}, sandbox, harness.StartOptions{})
	if got, want := cxJSON(sandbox.trans), cxTransformationJSON("openai.example", "ephemeral-CODEX_API_KEY", "openai-secret"); got != want {
		t.Fatalf("transformations:\n got %s\nwant %s", got, want)
	}
	if len(forwarded) != 1 || forwarded[0].EnvironmentVariableName != "CODEX_API_KEY" || !cxPlaceholder.MatchString(forwarded[0].Credential) {
		t.Fatalf("forwarded = %+v", forwarded)
	}
	if sandbox.envs[0]["CODEX_API_KEY"] != "ephemeral-CODEX_API_KEY" || strings.Contains(cxJSON(sandbox.envs[0]), "openai-secret") {
		t.Fatalf("spawn env = %v", sandbox.envs[0])
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > customizes real credentials when request transformations are unavailable
func TestTSCXCustomizesRealCredentialsWithoutTransformations(t *testing.T) {
	var warnings []string
	old := harnessutil.Warn
	harnessutil.Warn = func(m string) { warnings = append(warnings, m) }
	t.Cleanup(func() { harnessutil.Warn = old })

	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	sandbox := newCXRecSandbox(srv)
	var forwarded []harness.CredentialForwardingOptions
	cxStartWith(t, codex.Settings{
		Auth: harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "openai-secret"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			forwarded = append(forwarded, o)
			return "caller-managed-credential", nil
		},
	}, sandbox, harness.StartOptions{})
	if len(forwarded) != 1 || forwarded[0].Credential != "openai-secret" || forwarded[0].EnvironmentVariableName != "CODEX_API_KEY" {
		t.Fatalf("forwarded = %+v", forwarded)
	}
	if sandbox.envs[0]["CODEX_API_KEY"] != "caller-managed-credential" || strings.Contains(cxJSON(sandbox.envs[0]), "openai-secret") {
		t.Fatalf("spawn env = %v", sandbox.envs[0])
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %q, want none for a customized credential", warnings)
	}
	// An identity forwarder leaves the real credential in the sandbox: one warning.
	identity := newCXRecSandbox(srv)
	cxStartWith(t, codex.Settings{
		Auth: harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "openai-secret"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			return o.Credential, nil
		},
	}, identity, harness.StartOptions{SessionID: "s2", SessionWorkDir: "/vercel/sandbox/codex-s2"})
	if len(warnings) != 1 || warnings[0] != harnessutil.CredentialBrokeringUnavailableWarning {
		t.Fatalf("warnings = %q, want exactly the brokering-unavailable warning", warnings)
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > adds a Gateway placeholder when resuming direct authentication
func TestTSCXGatewayPlaceholderWhenResumingDirectAuthentication(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	sandbox := cxAdderSandbox{newCXRecSandbox(srv)}
	resume, err := harness.NewResumeSessionState(codex.HarnessID, map[string]any{
		"sandboxCredentialEnvironment": map[string]any{"CODEX_API_KEY": "saved-codex-placeholder"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cxStartWith(t, codex.Settings{Auth: harness.AuthEnvironment(map[string]string{"AI_GATEWAY_API_KEY": "current-gateway-secret"})},
		sandbox, harness.StartOptions{ResumeFrom: resume})
	env := sandbox.envs[0]
	if env["CODEX_API_KEY"] != "saved-codex-placeholder" || !cxPlaceholder.MatchString(env["AI_GATEWAY_API_KEY"]) || strings.Contains(cxJSON(env), "current-gateway-secret") {
		t.Fatalf("spawn env = %v", env)
	}
	if got, want := cxJSON(sandbox.trans), cxTransformationJSON("ai-gateway.vercel.sh", "saved-codex-placeholder", "current-gateway-secret"); got != want {
		t.Fatalf("transformations:\n got %s\nwant %s", got, want)
	}
}

// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > configures the standard OpenAI URL for brokered direct auth
func TestTSCXStandardOpenAIURLForBrokeredDirectAuth(t *testing.T) {
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey})
	t.Cleanup(srv.Close)
	sandbox := cxAdderSandbox{newCXRecSandbox(srv)}
	cxStartWith(t, codex.Settings{Auth: harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "openai-secret"})}, sandbox, harness.StartOptions{})
	credential := sandbox.envs[0]["CODEX_API_KEY"]
	if !cxPlaceholder.MatchString(credential) {
		t.Fatalf("sandbox credential = %q", credential)
	}
	if got, want := cxJSON(sandbox.trans), cxTransformationJSON("api.openai.com", credential, "openai-secret"); got != want {
		t.Fatalf("transformations:\n got %s\nwant %s", got, want)
	}
	if sandbox.envs[0]["OPENAI_BASE_URL"] != "https://api.openai.com/v1" {
		t.Fatalf("OPENAI_BASE_URL = %q", sandbox.envs[0]["OPENAI_BASE_URL"])
	}
}
