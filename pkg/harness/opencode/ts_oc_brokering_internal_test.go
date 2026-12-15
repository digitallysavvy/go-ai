package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

var ocPlaceholderRE = regexp.MustCompile(`^aisdkhc_[A-Za-z0-9_-]{43}$`)

type ocWrite struct{ Path, Content string }

// ocRecSandbox records the commands run and the text files written, like the
// TS sandbox stubs `runCommands` and `writes`.
type ocRecSandbox struct {
	*fakeSandbox
	rmu    sync.Mutex
	runs   []string
	writes []ocWrite
}

func (s *ocRecSandbox) Run(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.rmu.Lock()
	s.runs = append(s.runs, o.Command)
	s.rmu.Unlock()
	return s.fakeSandbox.Run(ctx, o)
}

func (s *ocRecSandbox) WriteTextFile(ctx context.Context, o providerutils.SandboxWriteTextFileOptions) error {
	s.rmu.Lock()
	s.writes = append(s.writes, ocWrite{o.Path, o.Content})
	s.rmu.Unlock()
	return s.fakeSandbox.WriteTextFile(ctx, o)
}

func (s *ocRecSandbox) Restricted() providerutils.SandboxSession { return s }

// ocNoAdder hides AddRequestTransformations (a sandbox without request
// transformation support).
type ocNoAdder struct{ harness.NetworkSandboxSession }

func ocStart(t *testing.T, h harness.Harness, sb harness.NetworkSandboxSession, id, workDir string, resume *harness.ResumeSessionState) harness.Session {
	t.Helper()
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: id, SessionWorkDir: workDir, SandboxSession: sb, ResumeFrom: resume})
	if err != nil {
		t.Fatalf("DoStart: %v", err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	return sess
}

func ocCreate(t *testing.T, s Settings) harness.Harness {
	t.Helper()
	h, err := CreateOpenCode(s)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func ocDetach(t *testing.T, s harness.Session) (*harness.ResumeSessionState, resumeStateData) {
	t.Helper()
	state, err := s.DoDetach(context.Background())
	if err != nil {
		t.Fatalf("DoDetach: %v", err)
	}
	var data resumeStateData
	if err := json.Unmarshal(state.Data, &data); err != nil {
		t.Fatal(err)
	}
	return state, data
}

func ocBearer(host string, path *harness.StringMatcher, header, placeholder, secret string) harness.RequestTransformation {
	return harness.RequestTransformation{
		Match: harness.RequestTransformationMatch{Host: host, Path: path, Headers: []harness.KeyValueMatcher{{
			Key: &harness.StringMatcher{Exact: header}, Value: &harness.StringMatcher{Exact: placeholder},
		}}},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{header: secret}},
	}
}

func ocServer(t *testing.T) *bridgetest.Server {
	return newServer(t, "oc-brokering", func(*bridgetest.Turn, map[string]any) {})
}

func ocUnsetenv(t *testing.T, names ...string) {
	for _, n := range names {
		r87bintegUnsetenv(t, n)
	}
}

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > brokers credentials when the sandbox supports additive request transformations
func TestTSOCBrokersCredentialsWithAdditiveTransformations(t *testing.T) {
	sb := newFakeSandbox(ocServer(t))
	var forwarded []harness.CredentialForwardingOptions
	h := ocCreate(t, Settings{
		Provider: "openai",
		Auth:     harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "openai-secret", "OPENAI_BASE_URL": "https://openai.example/v1"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			forwarded = append(forwarded, o)
			return "ephemeral-" + o.EnvironmentVariableName, nil
		},
	})
	session := ocStart(t, h, sb, "s1", "/workspace/project", nil)

	sb.addReqTransMu.Lock()
	first := sb.addReqTrans[0]
	calls := len(sb.addReqTrans)
	sb.addReqTransMu.Unlock()
	wantFirst := []harness.RequestTransformation{ocBearer("openai.example", &harness.StringMatcher{StartsWith: "/v1"}, "Authorization", "Bearer ephemeral-OPENAI_API_KEY", "Bearer openai-secret")}
	if calls != 1 || !reflect.DeepEqual(first, wantFirst) {
		t.Fatalf("addRequestTransformations = %d calls, first %+v, want %+v", calls, first, wantFirst)
	}
	if len(forwarded) != 1 || !ocPlaceholderRE.MatchString(forwarded[0].Credential) || forwarded[0].EnvironmentVariableName != "OPENAI_API_KEY" {
		t.Fatalf("forwarded credentials = %+v", forwarded)
	}
	sb.mu.Lock()
	envs := sb.spawnEnvs
	sb.mu.Unlock()
	if envs[0]["OPENAI_API_KEY"] != "ephemeral-OPENAI_API_KEY" {
		t.Fatalf("spawn OPENAI_API_KEY = %q", envs[0]["OPENAI_API_KEY"])
	}
	if blob, _ := json.Marshal(envs[0]); strings.Contains(string(blob), "openai-secret") {
		t.Fatalf("spawn env leaked the secret: %s", blob)
	}

	resumeFrom, data := ocDetach(t, session)
	saved := data.SandboxCredentialEnvironment
	if saved["OPENAI_API_KEY"] != "ephemeral-OPENAI_API_KEY" {
		t.Fatalf("saved credential environment = %v", saved)
	}

	// Resume with a different provider and the saved credential environment.
	savedData, _ := json.Marshal(map[string]any{"sandboxCredentialEnvironment": saved})
	resumedState := *resumeFrom
	resumedState.Data = savedData
	resumed := ocStart(t, ocCreate(t, Settings{Provider: "anthropic", Auth: harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "new-anthropic-secret"})}), sb, "s1", "/workspace/project", &resumedState)
	sb.mu.Lock()
	envs = sb.spawnEnvs
	sb.mu.Unlock()
	if len(envs) < 2 {
		t.Fatalf("spawns = %d, want at least 2", len(envs))
	}
	resumedCredential := envs[1]["ANTHROPIC_API_KEY"]
	if !ocPlaceholderRE.MatchString(resumedCredential) {
		t.Fatalf("resumed credential = %q", resumedCredential)
	}
	if _, has := envs[1]["OPENAI_API_KEY"]; has {
		t.Fatalf("the resumed spawn kept OPENAI_API_KEY: %v", envs[1])
	}
	if blob, _ := json.Marshal(envs[1]); strings.Contains(string(blob), "new-anthropic-secret") {
		t.Fatalf("resumed spawn env leaked the secret: %s", blob)
	}
	sb.addReqTransMu.Lock()
	second := sb.addReqTrans[1]
	sb.addReqTransMu.Unlock()
	wantSecond := []harness.RequestTransformation{ocBearer("api.anthropic.com", nil, "x-api-key", resumedCredential, "new-anthropic-secret")}
	if !reflect.DeepEqual(second, wantSecond) {
		t.Fatalf("second addRequestTransformations = %+v, want %+v", second, wantSecond)
	}
	_, next := ocDetach(t, resumed)
	if !reflect.DeepEqual(next.SandboxCredentialEnvironment, map[string]string{"ANTHROPIC_API_KEY": resumedCredential}) {
		t.Fatalf("next state credential environment = %v", next.SandboxCredentialEnvironment)
	}

	// A resumed state from an older version carries no credential environment.
	olderState := &harness.ResumeSessionState{Type: "resume-session", HarnessID: "opencode", SpecificationVersion: "harness-v1", Data: json.RawMessage(`{}`)}
	older := ocStart(t, ocCreate(t, Settings{Provider: "anthropic", Auth: harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "older-state-secret"})}), sb, "older-state", "/workspace/older-state", olderState)
	sb.mu.Lock()
	envs = sb.spawnEnvs
	sb.mu.Unlock()
	if len(envs) < 3 || !ocPlaceholderRE.MatchString(envs[2]["ANTHROPIC_API_KEY"]) {
		t.Fatalf("older-state spawn env = %v", envs)
	}
	if blob, _ := json.Marshal(envs[2]); strings.Contains(string(blob), "older-state-secret") {
		t.Fatalf("older-state spawn env leaked the secret: %s", blob)
	}
	_ = older
}

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > customizes real credentials when request transformations are unavailable
func TestTSOCCustomizesRealCredentialsWithoutTransformations(t *testing.T) {
	var warned []string
	old := harnessutil.Warn
	harnessutil.Warn = func(m string) { warned = append(warned, m) }
	t.Cleanup(func() { harnessutil.Warn = old })

	fake := newFakeSandbox(ocServer(t))
	sb := ocNoAdder{fake}
	var forwarded []harness.CredentialForwardingOptions
	h := ocCreate(t, Settings{
		Provider: "openai",
		Auth:     harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "openai-secret"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			forwarded = append(forwarded, o)
			return "caller-managed-credential", nil
		},
	})
	session := ocStart(t, h, sb, "s1", "/workspace/project", nil)
	if !reflect.DeepEqual(forwarded, []harness.CredentialForwardingOptions{{Credential: "openai-secret", EnvironmentVariableName: "OPENAI_API_KEY"}}) {
		t.Fatalf("forwarded = %+v", forwarded)
	}
	fake.mu.Lock()
	env := fake.spawnEnvs[0]
	fake.mu.Unlock()
	if env["OPENAI_API_KEY"] != "caller-managed-credential" {
		t.Fatalf("spawn OPENAI_API_KEY = %q", env["OPENAI_API_KEY"])
	}
	if blob, _ := json.Marshal(env); strings.Contains(string(blob), "openai-secret") {
		t.Fatalf("spawn env leaked the secret: %s", blob)
	}
	if len(warned) != 0 {
		t.Fatalf("warnings = %q, want none", warned)
	}
	if _, err := session.DoDetach(context.Background()); err != nil {
		t.Fatal(err)
	}

	identity := ocCreate(t, Settings{
		Provider: "openai",
		Auth:     harness.AuthEnvironment(map[string]string{"OPENAI_API_KEY": "openai-secret"}),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			return o.Credential, nil
		},
	})
	ocStart(t, identity, sb, "s2", "/workspace/project-2", nil)
	want := []string{"The sandbox implementation does not support configuring request transformations, so credential brokering does not work. Falling back to less secure credential forwarding."}
	if !reflect.DeepEqual(warned, want) {
		t.Fatalf("warnings = %q, want %q", warned, want)
	}
}

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > writes skills under sandbox HOME and starts OpenCode with that HOME
func TestTSOCWritesSkillsUnderSandboxHome(t *testing.T) {
	starts := make(chan map[string]any, 2)
	srv := newServer(t, "oc-skills", func(turn *bridgetest.Turn, start map[string]any) {
		starts <- start
		turn.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
			"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}})
	})
	sb := &ocRecSandbox{fakeSandbox: newFakeSandbox(srv)}
	session := ocStart(t, ocCreate(t, Settings{}), sb, "s1", "/workspace/project", nil)
	control, err := session.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Skills: []harness.Skill{{
			Name: "demo", Description: "Demo skill.", Content: "Use reference.md.",
			Files: []harness.SkillFile{{Path: "reference.md", Content: "# Reference"}},
		}}},
		Prompt: harness.TextPrompt("Use demo."), Emit: func(harness.StreamPart) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	start, _ := testwait.Recv(t, starts)
	testwait.Recv(t, control.Done())

	sb.rmu.Lock()
	runs := append([]string(nil), sb.runs...)
	writes := append([]ocWrite(nil), sb.writes...)
	sb.rmu.Unlock()
	has := func(list []string, s string) bool {
		for _, v := range list {
			if v == s {
				return true
			}
		}
		return false
	}
	if !has(runs, `printf "%s" "$HOME"`) || !has(runs, "mkdir -p '/home/vercel-sandbox/.agents/skills'") {
		t.Fatalf("run commands = %q", runs)
	}
	var skillWrites []ocWrite
	for _, w := range writes {
		if strings.Contains(w.Path, "/demo/") {
			skillWrites = append(skillWrites, w)
		}
	}
	wantWrites := []ocWrite{
		{"/home/vercel-sandbox/.agents/skills/demo/SKILL.md", "---\nname: demo\ndescription: Demo skill.\n---\n\nUse reference.md."},
		{"/home/vercel-sandbox/.agents/skills/demo/reference.md", "# Reference"},
	}
	if len(skillWrites) != 2 {
		t.Fatalf("skill writes = %+v, want exactly 2", skillWrites)
	}
	for _, w := range wantWrites {
		found := false
		for _, g := range skillWrites {
			found = found || g == w
		}
		if !found {
			t.Fatalf("skill writes = %+v, missing %+v", skillWrites, w)
		}
	}
	if !reflect.DeepEqual(start["readableSkillRoots"], []any{"/home/vercel-sandbox/.agents/skills/demo"}) {
		t.Fatalf("start readableSkillRoots = %v", start["readableSkillRoots"])
	}
	for _, w := range writes {
		if strings.Contains(w.Path, "/.opencode/") || strings.HasPrefix(w.Path, "/workspace/project/") {
			t.Fatalf("unexpected write %q", w.Path)
		}
	}
	sb.mu.Lock()
	env := sb.spawnEnvs[len(sb.spawnEnvs)-1]
	command := sb.spawnCommands[len(sb.spawnCommands)-1]
	sb.mu.Unlock()
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "BRIDGE_CHANNEL_TOKEN"} {
		if _, has := env[k]; has {
			t.Errorf("spawn env has %s", k)
		}
	}
	// TS pins the test-mocked version "0.0.0-test"; Go asserts the adapter's own client app.
	if env["AI_SDK_HARNESS_CLIENT_APP"] != clientApp || !strings.HasPrefix(clientApp, "ai-sdk-harness-opencode/") {
		t.Errorf("AI_SDK_HARNESS_CLIENT_APP = %q", env["AI_SDK_HARNESS_CLIENT_APP"])
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(env["BRIDGE_AUTH_PUBLIC_KEY"]) {
		t.Errorf("BRIDGE_AUTH_PUBLIC_KEY = %q", env["BRIDGE_AUTH_PUBLIC_KEY"])
	}
	for _, want := range []string{
		"node '/home/vercel-sandbox/.ai-sdk-harness/.harness-bootstrap/opencode/bridge.mjs'",
		"--bootstrap-dir '/home/vercel-sandbox/.ai-sdk-harness/.harness-bootstrap/opencode'",
		"--skills-dir '/home/vercel-sandbox/.agents/skills'",
	} {
		if !strings.Contains(command, want) {
			t.Errorf("spawn command %q lacks %q", command, want)
		}
	}
}

// ocFakeFetch routes the host's HTTP calls (the TS tests replace
// globalThis.fetch) and records the requests.
type ocFakeFetch struct {
	mu   sync.Mutex
	reqs []*http.Request
	body string
}

func (f *ocFakeFetch) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	f.mu.Unlock()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(f.body)), Request: r}, nil
}

func ocAuthStore(t *testing.T, content string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode", "auth.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", dir)
}

func ocExpiry() int64 { return time.Now().Add(time.Hour).UnixMilli() }

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > keeps GitLab OAuth and AI access tokens outside a brokered sandbox
func TestTSOCKeepsGitLabTokensOutsideBrokeredSandbox(t *testing.T) {
	ocUnsetenv(t, "AI_GATEWAY_API_KEY", "VERCEL_OIDC_TOKEN", "GITLAB_TOKEN")
	ocAuthStore(t, `{"gitlab":{"type":"oauth","access":"gitlab-oauth-access-token","refresh":"gitlab-oauth-refresh-token","expires":`+itoa(ocExpiry())+`}}`)
	fetch := &ocFakeFetch{body: `{"token":"gitlab-ai-access-token","headers":{"x-gitlab-routing-token":"routing-token"}}`}
	oldTransport := http.DefaultClient.Transport
	http.DefaultClient.Transport = fetch
	t.Cleanup(func() { http.DefaultClient.Transport = oldTransport })

	starts := make(chan map[string]any, 2)
	srv := newServer(t, "oc-gitlab", func(turn *bridgetest.Turn, start map[string]any) {
		starts <- start
		turn.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
			"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}})
	})
	sb := newFakeSandbox(srv)
	session := ocStart(t, ocCreate(t, Settings{Provider: "gitlab"}), sb, "s1", "/workspace/project", nil)
	control, err := session.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Model: "gitlab/duo-chat-sonnet-4-5"},
		Prompt:       harness.TextPrompt("Hello"), Emit: func(harness.StreamPart) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	start, _ := testwait.Recv(t, starts)
	testwait.Recv(t, control.Done())
	serializedStart, _ := json.Marshal(start)
	sb.mu.Lock()
	env := sb.spawnEnvs[0]
	sb.mu.Unlock()
	serializedEnv, _ := json.Marshal(env)

	fetch.mu.Lock()
	reqs := fetch.reqs
	fetch.mu.Unlock()
	if len(reqs) != 1 || reqs[0].URL.String() != "https://gitlab.com/api/v4/ai/third_party_agents/direct_access" ||
		reqs[0].Header.Get("Authorization") != "Bearer gitlab-oauth-access-token" || reqs[0].Header.Get("Content-Type") != "application/json" {
		t.Fatalf("direct access requests = %+v", reqs)
	}
	sb.addReqTransMu.Lock()
	n := len(sb.addReqTrans)
	sb.addReqTransMu.Unlock()
	if n != 1 {
		t.Fatalf("addRequestTransformations calls = %d, want 1", n)
	}
	if start["model"] != "ai-sdk-gitlab-anthropic/duo-chat-sonnet-4-5" {
		t.Fatalf("start model = %v", start["model"])
	}
	for _, secret := range []string{"gitlab-oauth-access-token", "gitlab-oauth-refresh-token", "gitlab-ai-access-token"} {
		if strings.Contains(string(serializedStart), secret) {
			t.Errorf("start frame leaks %s", secret)
		}
		if strings.Contains(string(serializedEnv), secret) {
			t.Errorf("spawn env leaks %s", secret)
		}
	}
	if _, has := env["OPENCODE_AUTH_CONTENT"]; has {
		t.Errorf("spawn env has OPENCODE_AUTH_CONTENT")
	}
}

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > brokers a native GitHub Copilot subscription with direct auth when VERCEL_OIDC_TOKEN is set
func TestTSOCBrokersNativeGitHubCopilotSubscription(t *testing.T) {
	ocUnsetenv(t, "AI_GATEWAY_API_KEY", "GITHUB_TOKEN", "GITHUB_COPILOT_TOKEN")
	t.Setenv("VERCEL_OIDC_TOKEN", "vercel-oidc-token")
	ocAuthStore(t, `{"github-copilot":{"type":"oauth","access":"copilot-oauth-access-token","refresh":"copilot-oauth-refresh-token","expires":`+itoa(ocExpiry())+`}}`)
	sb := newFakeSandbox(ocServer(t))
	ocStart(t, ocCreate(t, Settings{Auth: harness.AuthMode(harness.AuthModeDirect), Provider: "github-copilot"}), sb, "s1", "/workspace/project", nil)
	sb.mu.Lock()
	env := sb.spawnEnvs[0]
	sb.mu.Unlock()
	serialized, _ := json.Marshal(env)
	var authContent map[string]struct {
		Access string `json:"access"`
	}
	if err := json.Unmarshal([]byte(env["OPENCODE_AUTH_CONTENT"]), &authContent); err != nil {
		t.Fatalf("OPENCODE_AUTH_CONTENT = %q: %v", env["OPENCODE_AUTH_CONTENT"], err)
	}
	token := authContent["github-copilot"].Access
	if !ocPlaceholderRE.MatchString(token) {
		t.Fatalf("sandbox access token = %q", token)
	}
	sb.addReqTransMu.Lock()
	calls := sb.addReqTrans
	sb.addReqTransMu.Unlock()
	if len(calls) != 1 || len(calls[0]) != 1 {
		t.Fatalf("addRequestTransformations = %+v", calls)
	}
	got := calls[0][0]
	if got.Match.Host != "api.githubcopilot.com" ||
		!reflect.DeepEqual(got.Match.Headers, []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: "Authorization"}, Value: &harness.StringMatcher{Exact: "Bearer " + token}}}) ||
		!reflect.DeepEqual(got.Transform.Headers, map[string]string{"Authorization": "Bearer copilot-oauth-refresh-token"}) {
		t.Fatalf("transformation = %+v", got)
	}
	for _, k := range []string{"AI_GATEWAY_API_KEY", "AI_GATEWAY_BASE_URL"} {
		if _, has := env[k]; has {
			t.Errorf("spawn env has %s", k)
		}
	}
	for _, secret := range []string{"vercel-oidc-token", "copilot-oauth-access-token", "copilot-oauth-refresh-token"} {
		if strings.Contains(string(serialized), secret) {
			t.Errorf("spawn env leaks %s", secret)
		}
	}
}

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > passes native config through prompts, compaction, and resumed sessions
func TestTSOCPassesNativeConfigThroughPromptsCompactionAndResume(t *testing.T) {
	// TS emits `bridge-thread` on the mocked channel BEFORE the compaction, so
	// the compact start already carries resumeSessionId. Here a scripted bridge
	// leg sends the thread frame right after its hello and answers every start
	// with a finish.
	var mu sync.Mutex
	var starts []map[string]any
	var seq float64
	next := func() float64 { seq++; return seq }
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey, OnConnection: func(leg *bridgetest.Leg) {
		leg.Send(map[string]any{"type": "bridge-hello", "state": "idle"})
		if leg.N == 1 {
			leg.Send(map[string]any{"type": "bridge-thread", "threadId": "opencode-session", "seq": next()})
		}
		leg.OnMessage(func(frame map[string]any) {
			if frame["type"] != "start" {
				return
			}
			mu.Lock()
			starts = append(starts, frame)
			mu.Unlock()
			f := ocHIFinish()
			f["seq"] = next()
			leg.Send(f)
		})
	}})
	t.Cleanup(srv.Close)
	sb := newFakeSandbox(srv)

	mcpServers := map[string]any{"context7": map[string]any{"type": "remote", "url": "https://mcp.context7.com/mcp"}}
	openCodeConfig := map[string]any{"agent": map[string]any{"general": map[string]any{"model": "openai/gpt-5.4-mini"}}}
	h := ocCreate(t, Settings{
		Auth:           harness.AuthEnvironment(map[string]string{"AI_GATEWAY_API_KEY": "gateway-key"}),
		OpenCodeConfig: openCodeConfig, ReasoningVariant: "high", MCPServers: mcpServers, StartupTimeout: 2 * time.Second,
	})
	filtering := &harness.BuiltinToolFiltering{Mode: harness.BuiltinToolFilteringDeny, ToolNames: []string{"read"}}
	startOpts := harness.StartOptions{
		SessionID: "s1", Headers: map[string]string{"x-tenant": "acme"}, SandboxSession: sb,
		SessionWorkDir: "/workspace/project", BuiltinToolFiltering: filtering,
	}
	sess, err := h.DoStart(context.Background(), startOpts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	// Wait until the session has the thread id (TS emits it synchronously).
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		s := sess.(*session)
		s.mu.Lock()
		id := s.latestOpenCodeSessionID
		s.mu.Unlock()
		if id == "opencode-session" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the session never saw the bridge-thread frame")
		}
	}

	checkStart := func(label string, start map[string]any, operation string, extra map[string]any) {
		t.Helper()
		want := map[string]any{
			"type": "start", "operation": operation, "openCodeConfig": openCodeConfig,
			"inactiveBuiltinToolNames": []any{"read"}, "mcpServers": mcpServers,
			"headers": map[string]any{"x-tenant": "acme"}, "resumeSessionId": "opencode-session",
		}
		for k, v := range extra {
			want[k] = v
		}
		for k, v := range want {
			gb, _ := json.Marshal(start[k])
			wb, _ := json.Marshal(v)
			if string(gb) != string(wb) {
				t.Errorf("%s: %s = %s, want %s", label, k, gb, wb)
			}
		}
		if _, has := start["builtinToolFiltering"]; has {
			t.Errorf("%s: the start frame carries builtinToolFiltering", label)
		}
	}
	lastStart := func(n int) map[string]any {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(starts) != n {
			t.Fatalf("start frames = %d, want %d", len(starts), n)
		}
		return starts[n-1]
	}

	if err := sess.DoCompact(context.Background(), ""); err != nil {
		t.Fatalf("DoCompact: %v", err)
	}
	checkStart("compact", lastStart(1), "compact", nil)

	first, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Model: "anthropic/agent-model", Instructions: "be concise"},
		Prompt:       harness.TextPrompt("think"), Emit: func(harness.StreamPart) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	testwait.Recv(t, first.Done())
	checkStart("first prompt", lastStart(2), "prompt", map[string]any{"prompt": "think", "instructions": "be concise", "model": "anthropic/agent-model", "variant": "high"})

	resumeFrom, err := sess.DoDetach(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	startOpts.ResumeFrom = resumeFrom
	resumed, err := h.DoStart(context.Background(), startOpts)
	if err != nil {
		t.Fatalf("DoStart (resumed): %v", err)
	}
	t.Cleanup(func() { _ = resumed.DoDestroy(context.Background()) })
	resumedTurn, err := resumed.DoPromptTurn(context.Background(), harness.PromptTurnOptions{
		TurnSettings: harness.TurnSettings{Instructions: "be concise"},
		Prompt:       harness.TextPrompt("resume thinking"), Emit: func(harness.StreamPart) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	testwait.Recv(t, resumedTurn.Done())
	checkStart("resumed prompt", lastStart(3), "prompt", map[string]any{"prompt": "resume thinking", "instructions": "be concise", "variant": "high"})
}
