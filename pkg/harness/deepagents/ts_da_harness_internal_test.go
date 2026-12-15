package deepagents

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var (
	daPublicKeyRE   = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	daPlaceholderRE = regexp.MustCompile(`^aisdkhc_[A-Za-z0-9_-]{43}$`)
)

func daFinish() map[string]any {
	return map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 1}}}
}

// daTurn starts a session on a fresh fake sandbox, runs one prompt turn and
// returns the start frame the bridge received.
func daTurn(t *testing.T, settings Settings, start harness.StartOptions, turn harness.PromptTurnOptions) (map[string]any, *fakeSandbox) {
	t.Helper()
	got := make(chan map[string]any, 1)
	srv := newServer(t, "", func(tn *bridgetest.Turn, s map[string]any) { got <- s; tn.Emit(daFinish()) })
	sb := newFakeSandbox(srv)
	start.SandboxSession = sb
	if start.SessionID == "" {
		start.SessionID = "test-session"
	}
	if start.SessionWorkDir == "" {
		start.SessionWorkDir = "/vercel/sandbox/deepagents-test-session"
	}
	sess, err := CreateDeepAgents(settings).DoStart(context.Background(), start)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	if turn.Emit == nil {
		turn.Emit = func(harness.StreamPart) {}
	}
	control, err := sess.DoPromptTurn(context.Background(), turn)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := testwait.Recv(t, got)
	testwait.Recv(t, control.Done())
	return s, sb
}

// Input differences: the TS test pins the mocked client version 0.0.0-test, Go asserts its own Version; the public key regex and the 43-char shape are the TS ones.
// TS: packages/harness-deepagents/src/deepagents-harness.test.ts :: createDeepAgents > passes the harness client app to the bridge environment
func TestTSDAPassesClientAppToBridgeEnvironment(t *testing.T) {
	start, sb := daTurn(t, Settings{}, harness.StartOptions{}, harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Model: "agent-model"}, Prompt: harness.TextPrompt("Hello")})
	sb.mu.Lock()
	defer sb.mu.Unlock()
	env, cmd := sb.spawnEnvs[0], sb.spawnCommands[0]
	if env["AI_SDK_HARNESS_CLIENT_APP"] != "ai-sdk-harness-deepagents/"+Version {
		t.Fatalf("client app = %q", env["AI_SDK_HARNESS_CLIENT_APP"])
	}
	if !daPublicKeyRE.MatchString(env["BRIDGE_AUTH_PUBLIC_KEY"]) {
		t.Fatalf("public key = %q", env["BRIDGE_AUTH_PUBLIC_KEY"])
	}
	if _, ok := env["BRIDGE_CHANNEL_TOKEN"]; ok {
		t.Fatal("spawn env carries BRIDGE_CHANNEL_TOKEN")
	}
	for _, want := range []string{
		"node '/home/vercel-sandbox/.ai-sdk-harness/.harness-bootstrap/deepagents/bridge.mjs'",
		"--home-dir '/home/vercel-sandbox'",
		"--bootstrap-dir '/home/vercel-sandbox/.ai-sdk-harness/.harness-bootstrap/deepagents'",
	} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("spawn command %q lacks %q", cmd, want)
		}
	}
	if start["type"] != "start" || start["model"] != "agent-model" {
		t.Fatalf("start = %#v", start)
	}
}

// TS: packages/harness-deepagents/src/deepagents-harness.test.ts :: createDeepAgents > passes inline images through the bridge prompt
func TestTSDAPassesInlineImagesThroughBridgePrompt(t *testing.T) {
	start, _ := daTurn(t, Settings{}, harness.StartOptions{}, harness.PromptTurnOptions{Prompt: harness.Prompt{Message: &types.Message{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "Describe this image."},
		types.FileContent{MediaType: "image/png", Data: []byte{1, 2, 3}},
	}}}})
	want := []any{
		map[string]any{"type": "text", "text": "Describe this image."},
		map[string]any{"type": "image", "mediaType": "image/png", "data": base64.StdEncoding.EncodeToString([]byte{1, 2, 3})},
	}
	if start["type"] != "start" || !reflect.DeepEqual(start["prompt"], want) || want[1].(map[string]any)["data"] != "AQID" {
		t.Fatalf("start = %#v", start)
	}
}

// TS: packages/harness-deepagents/src/deepagents-harness.test.ts :: createDeepAgents > passes headers to the bridge for Gateway and direct auth
func TestTSDAPassesHeadersForGatewayAndDirectAuth(t *testing.T) {
	for _, c := range []struct{ id, key, val string }{
		{"gateway", "AI_GATEWAY_API_KEY", "gateway-key"},
		{"direct", "ANTHROPIC_API_KEY", "anthropic-key"},
	} {
		start, _ := daTurn(t, Settings{Auth: harness.AuthEnvironment(map[string]string{c.key: c.val})},
			harness.StartOptions{SessionID: c.id, SessionWorkDir: "/vercel/sandbox/deepagents-" + c.id, Headers: map[string]string{"x-tenant": "acme"}},
			harness.PromptTurnOptions{Prompt: harness.TextPrompt("Hello")})
		if start["type"] != "start" || !reflect.DeepEqual(start["headers"], map[string]any{"x-tenant": "acme"}) {
			t.Fatalf("%s: start = %#v", c.id, start)
		}
	}
}

// TS: packages/harness-deepagents/src/deepagents-harness.test.ts :: createDeepAgents > adds a Gateway placeholder when resuming Anthropic authentication
func TestTSDAAddsGatewayPlaceholderWhenResumingAnthropicAuth(t *testing.T) {
	srv := newServer(t, "", func(*bridgetest.Turn, map[string]any) {})
	sb := newFakeSandbox(srv)
	resume, err := harness.NewResumeSessionState("deepagents", map[string]any{
		"sandboxCredentialEnvironment": map[string]any{"ANTHROPIC_API_KEY": "saved-anthropic-placeholder"}})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := CreateDeepAgents(Settings{Auth: harness.AuthEnvironment(map[string]string{"AI_GATEWAY_API_KEY": "current-gateway-secret"})}).DoStart(context.Background(), harness.StartOptions{
		SessionID: "test-session", SessionWorkDir: "/vercel/sandbox/deepagents-test-session", SandboxSession: sb, ResumeFrom: resume})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	sb.mu.Lock()
	env := sb.spawnEnvs[0]
	sb.mu.Unlock()
	if env["ANTHROPIC_API_KEY"] != "saved-anthropic-placeholder" || !daPlaceholderRE.MatchString(env["AI_GATEWAY_API_KEY"]) {
		t.Fatalf("spawn env = %v", env)
	}
	blob, _ := json.Marshal(env)
	if strings.Contains(string(blob), "current-gateway-secret") {
		t.Fatalf("spawn env leaked the gateway secret: %s", blob)
	}
	want := []harness.RequestTransformation{{
		Match: harness.RequestTransformationMatch{Host: "ai-gateway.vercel.sh", Headers: []harness.KeyValueMatcher{{
			Key: &harness.StringMatcher{Exact: "x-api-key"}, Value: &harness.StringMatcher{Exact: "saved-anthropic-placeholder"}}}},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{"x-api-key": "current-gateway-secret"}},
	}}
	sb.addReqTransMu.Lock()
	defer sb.addReqTransMu.Unlock()
	found := false
	for _, c := range sb.addReqTrans {
		found = found || reflect.DeepEqual(c, want)
	}
	if !found {
		t.Fatalf("addRequestTransformations calls = %+v, want one equal to %+v", sb.addReqTrans, want)
	}
}

// TS: packages/harness-deepagents/src/deepagents-harness.test.ts :: createDeepAgents > customizes real credentials when request transformations are unavailable
func TestTSDACustomizesRealCredentialsWithoutTransformations(t *testing.T) {
	var warnings []string
	orig := harnessutil.Warn
	harnessutil.Warn = func(m string) { warnings = append(warnings, m) }
	t.Cleanup(func() { harnessutil.Warn = orig })
	start := func(settings Settings, id string) *basicNetworkSandbox {
		srv := newServer(t, "", func(*bridgetest.Turn, map[string]any) {})
		sb := &basicNetworkSandbox{inner: newFakeSandbox(srv)}
		sess, err := CreateDeepAgents(settings).DoStart(context.Background(), harness.StartOptions{
			SessionID: id, SessionWorkDir: "/vercel/sandbox/deepagents-" + id, SandboxSession: sb})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
		return sb
	}
	var forwarded []harness.CredentialForwardingOptions
	sb := start(Settings{
		Auth: harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "anthropic-secret"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			forwarded = append(forwarded, o)
			return "caller-managed-credential", nil
		},
	}, "test-session")
	if !reflect.DeepEqual(forwarded, []harness.CredentialForwardingOptions{{Credential: "anthropic-secret", EnvironmentVariableName: "ANTHROPIC_API_KEY"}}) {
		t.Fatalf("forwarded = %+v", forwarded)
	}
	sb.inner.mu.Lock()
	env := sb.inner.spawnEnvs[0]
	sb.inner.mu.Unlock()
	blob, _ := json.Marshal(env)
	if env["ANTHROPIC_API_KEY"] != "caller-managed-credential" || strings.Contains(string(blob), "anthropic-secret") || len(warnings) != 0 {
		t.Fatalf("env = %s, warnings = %v", blob, warnings)
	}
	start(Settings{
		Auth: harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "anthropic-secret"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			return o.Credential, nil
		},
	}, "identity-session")
	want := "The sandbox implementation does not support configuring request transformations, so credential brokering does not work. Falling back to less secure credential forwarding."
	if !reflect.DeepEqual(warnings, []string{want}) {
		t.Fatalf("warnings = %q, want exactly one %q", warnings, want)
	}
}

// Go input difference: skillsChanged:false is omitted from the Go wire frame (omitempty); the bridge reads absent as false, so absent-or-false is accepted.
// TS: packages/harness-deepagents/src/deepagents-harness.test.ts :: createDeepAgents > passes thinking configuration to the bridge
func TestTSDAPassesThinkingConfigurationToBridge(t *testing.T) {
	start, _ := daTurn(t, Settings{Effort: "max", Thinking: &ThinkingConfig{Type: ThinkingTypeAdaptive, Display: "summarized"}},
		harness.StartOptions{}, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Think carefully.")})
	if v, has := start["skillsChanged"]; has && v != false {
		t.Fatalf("skillsChanged = %v", v)
	}
	delete(start, "skillsChanged")
	want := map[string]any{
		"effort": "max", "prompt": "Think carefully.",
		"skillsPaths": []any{"/vercel/sandbox/deepagents-test-session/.agents/skills", "/home/vercel-sandbox/.agents/skills"},
		"thinking":    map[string]any{"display": "summarized", "type": "adaptive"},
		"tools":       []any{}, "type": "start",
	}
	if !reflect.DeepEqual(start, want) {
		t.Fatalf("start = %#v\nwant   %#v", start, want)
	}
}

// Go input difference: the endpoint URL is a ws:// URL of the test bridge server (TS pins wss://sandbox.example/bridge?existing=value through a fake WebSocket), so the URL is not asserted; the endpoint headers on both handshakes prove the PortEndpoint override is used over the sandbox's own endpoint.
// TS: packages/harness-deepagents/src/deepagents-harness.test.ts :: createDeepAgents > ignores mintBridgeToken, keeps the private key on the host, and passes endpoint headers when attaching
func TestTSDAIgnoresMintBridgeTokenKeepsPrivateKeyAndPassesEndpointHeaders(t *testing.T) {
	buf := r91toolsCaptureLog(t)
	srv := newServer(t, "", func(*bridgetest.Turn, map[string]any) {})
	sb := newFakeSandbox(srv)
	minted := false
	reconnect := bridge.ReconnectOptions{MaxElapsed: 120 * time.Second, InitialDelay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}
	headers := map[string]string{"E2B-Traffic-Access-Token": "traffic-token"}
	h := CreateDeepAgents(Settings{
		MintBridgeToken: func(id string) string { minted = true; return "token-for-" + id },
		PortEndpoint:    &harness.PortEndpoint{URL: "ws://" + srv.Addr() + "/?existing=value", Headers: headers},
		Reconnect:       reconnect, KeepAlive: 100 * time.Millisecond,
	})
	if want := "The deepagents harness ignores the deprecated `mintBridgeToken` setting. Sandbox bridge authentication now uses an adapter-generated key pair.\n"; buf.String() != want {
		t.Fatalf("creation warnings = %q", buf.String())
	}
	opts := harness.StartOptions{SessionID: "test-session", SessionWorkDir: "/vercel/sandbox/deepagents-test-session", SandboxSession: sb}
	sess, err := h.DoStart(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	sb.mu.Lock()
	spawnEnvs := append([]map[string]string(nil), sb.spawnEnvs...)
	sb.mu.Unlock()
	if !daPublicKeyRE.MatchString(spawnEnvs[0]["BRIDGE_AUTH_PUBLIC_KEY"]) {
		t.Fatalf("public key = %q", spawnEnvs[0]["BRIDGE_AUTH_PUBLIC_KEY"])
	}
	resume, err := sess.DoDetach(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var data resumeStateData
	if err := json.Unmarshal(resume.Data, &data); err != nil || data.Bridge == nil {
		t.Fatalf("resume data = %s, err %v", resume.Data, err)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(data.Bridge.PrivateKey) || data.Bridge.PrivateKey != bridgeauthkeys.Testing().PrivateKey {
		t.Fatalf("private key = %q", data.Bridge.PrivateKey)
	}
	if all, _ := json.Marshal(spawnEnvs); strings.Contains(string(all), data.Bridge.PrivateKey) {
		t.Fatal("the private key reached the sandbox environment")
	}
	opts.ResumeFrom = resume
	attached, err := h.DoStart(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = attached.DoDetach(context.Background()) })
	if minted {
		t.Fatal("mintBridgeToken was called")
	}
	for name, s := range map[string]harness.Session{"initial": sess, "attached": attached} {
		ch := s.(*session).p.channel
		if ch.ReconnectOptions() != reconnect || ch.KeepAlive() != 100*time.Millisecond {
			t.Fatalf("%s channel reconnect %+v keepalive %v", name, ch.ReconnectOptions(), ch.KeepAlive())
		}
	}
	hs := srv.HandshakeHeaders()
	for deadline := time.Now().Add(2 * time.Second); len(hs) < 2 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
		hs = srv.HandshakeHeaders()
	}
	if len(hs) != 2 || hs[0].Get("E2B-Traffic-Access-Token") != "traffic-token" || hs[1].Get("E2B-Traffic-Access-Token") != "traffic-token" {
		t.Fatalf("handshakes = %v", hs)
	}
}
