package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// TS acp-v1-bridge-environment.test.ts "round-trips custom extension
// methods" ({agent, customExtensionMethods: ['example/task']}). The bundle
// (bridge.mjs, 758b08ba3) reads the key `customExtensionMethods` with
// z.array(z.string()).optional(), so the payload is pinned byte for byte.
func TestR112harnportBridgeEnvironmentCustomExtensionMethods(t *testing.T) {
	agent := agentLaunch{Command: "fake-acp-agent", Args: []string{}}
	cases := []struct {
		name    string
		methods []string
		want    string
	}{
		{"set", []string{"example/task"}, `{"agent":{"command":"fake-acp-agent","args":[]},"customExtensionMethods":["example/task"]}`},
		{"nil is omitted", nil, `{"agent":{"command":"fake-acp-agent","args":[]}}`},
		{"empty non-nil is []", []string{}, `{"agent":{"command":"fake-acp-agent","args":[]},"customExtensionMethods":[]}`},
		{"two names keep order", []string{"cursor/task", "x/y"}, `{"agent":{"command":"fake-acp-agent","args":[]},"customExtensionMethods":["cursor/task","x/y"]}`},
	}
	for _, c := range cases {
		got := createBridgeEnvironment(bridgeConfiguration{Agent: agent, CustomExtensionMethods: c.methods})[BridgeConfigurationEnv]
		if got != c.want {
			t.Errorf("%s: got  %s\nwant %s", c.name, got, c.want)
		}
	}
	// Key order follows TS createACPBridgeEnvironment: after
	// askUserQuestionsRequestMethod, before hostToolMcpTransport.
	got := createBridgeEnvironment(bridgeConfiguration{
		Agent: agent, SessionMeta: map[string]any{}, ClientCapabilities: map[string]any{"subagents": true},
		AskUserQuestionsRequestMethod: "q/ask", CustomExtensionMethods: []string{"cursor/task"},
		HostToolMCPTransport: HostToolMCPHTTP, NonTextContentTypes: []NonTextContentType{NonTextContentImage}, WriteProtectedPaths: []string{".cursor"},
	})[BridgeConfigurationEnv]
	want := `{"agent":{"command":"fake-acp-agent","args":[]},"sessionMeta":{},"clientCapabilities":{"subagents":true},"askUserQuestionsRequestMethod":"q/ask","customExtensionMethods":["cursor/task"],"hostToolMcpTransport":"http","nonTextContentTypes":["image"],"writeProtectedPaths":[".cursor"]}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// The settings value reaches the environment the sandbox spawns the bridge
// with, in all three nil / empty / set states.
func TestR112harnportCustomExtensionMethodsReachSpawnEnvironment(t *testing.T) {
	for _, c := range []struct {
		name    string
		methods []string
		has     string
	}{
		{"nil", nil, ""},
		{"empty", []string{}, `"customExtensionMethods":[]`},
		{"set", []string{"example/task"}, `"customExtensionMethods":["example/task"]`},
	} {
		srv := newServer(t, "cem-token", func(*bridgetest.Turn, map[string]any) {})
		sandbox := newFakeSandbox(srv)
		h, err := CreateACP(testSettings(func(s *Settings) { s.CustomExtensionMethods = c.methods }))
		if err != nil {
			t.Fatal(err)
		}
		sess, err := h.DoStart(context.Background(), harness.StartOptions{
			SessionID: "cem-session", SessionWorkDir: "/workspace/user-project", SandboxSession: sandbox,
		})
		if err != nil {
			t.Fatal(err)
		}
		sandbox.mu.Lock()
		spawnEnv := sandbox.spawnEnvs[len(sandbox.spawnEnvs)-1]
		sandbox.mu.Unlock()
		_ = sess.DoDestroy(context.Background())
		got := spawnEnv[BridgeConfigurationEnv]
		if c.has == "" && strings.Contains(got, "customExtensionMethods") {
			t.Errorf("%s: key must be omitted: %s", c.name, got)
		}
		if c.has != "" && !strings.Contains(got, c.has) {
			t.Errorf("%s: %s lacks %s", c.name, got, c.has)
		}
	}
}

// A method name is caller data the bridge registers as a JSON-RPC handler:
// unsafe names fail CreateACP (no bridge, no request), duplicates and
// ordinary names pass. TS accepts any string (security question in the
// report).
func TestR112harnportValidateCustomExtensionMethods(t *testing.T) {
	for _, bad := range []string{
		"", " ", "\t", "a\x00b", "a\nb", "a\rb", "\x7f", "a\u0085b", "a b",
		"session/request_permission", "session/update", "fs/read_text_file", "fs/write_text_file",
		"terminal/create", "terminal/output", "terminal/release", "terminal/wait_for_exit", "terminal/kill",
		"$/cancel_request", "rpc.discover", "q/ask",
	} {
		_, err := CreateACP(testSettings(func(s *Settings) {
			s.AskUserQuestions = &AskUserQuestionsSettings{RequestMethod: "q/ask"}
			s.CustomExtensionMethods = []string{"cursor/task", bad}
		}))
		if err == nil || !strings.Contains(err.Error(), "ACP customExtensionMethods entries must be") {
			t.Errorf("entry %q: err = %v", bad, err)
		}
	}
	for _, good := range [][]string{nil, {}, {"cursor/task"}, {"cursor/task", "cursor/task"}, {"example/task", "_vendor/x", "Cursor/Task"}} {
		if _, err := CreateACP(testSettings(func(s *Settings) { s.CustomExtensionMethods = good })); err != nil {
			t.Errorf("%v: %v", good, err)
		}
	}
}

// TS 8728f4d47d class: caller-supplied credential, header and environment
// values stay literal on their way into the bridge environment (a "!cmd"
// value, $VAR and ${VAR} included), even when the host sets such a variable.
var r112harnportLiterals = []string{
	"!printf command-ran", "$HARNESS_R112_SECRET", "tenant-${HARNESS_R112_SECRET}", "$!literal-$$HARNESS_R112_SECRET",
	"$(printf command-ran)", "`printf command-ran`", "~/secret", "%HARNESS_R112_SECRET%", "{env:HARNESS_R112_SECRET}", "{file:/etc/passwd}",
}

func TestR112harnportBridgeEnvironmentValuesAreLiteral(t *testing.T) {
	t.Setenv("HARNESS_R112_SECRET", "expanded-secret")
	for _, v := range r112harnportLiterals {
		env := createBridgeEnvironment(bridgeConfiguration{
			Agent:                  agentLaunch{Command: "agent", Args: []string{v}},
			Authentication:         &Authentication{MethodID: "api-key", Meta: map[string]any{"apiKey": v}},
			SessionMeta:            map[string]any{"opaqueCredential": v},
			ProviderAuthentication: &bridgeProviderAuth{Type: "direct", Env: map[string]any{"API_KEY": v}},
			ClientCapabilities:     map[string]any{"header": v},
		})
		var got struct {
			Agent                  struct{ Args []string }
			Authentication         struct{ Meta map[string]string }
			SessionMeta            map[string]string
			ProviderAuthentication struct{ Env map[string]string }
			ClientCapabilities     map[string]string
		}
		if err := json.Unmarshal([]byte(env[BridgeConfigurationEnv]), &got); err != nil {
			t.Fatal(err)
		}
		if got.Agent.Args[0] != v || got.Authentication.Meta["apiKey"] != v || got.SessionMeta["opaqueCredential"] != v ||
			got.ProviderAuthentication.Env["API_KEY"] != v || got.ClientCapabilities["header"] != v {
			t.Errorf("value %q did not arrive literally: %s", v, env[BridgeConfigurationEnv])
		}
	}
}

func TestR112harnportSettingsEnvReachesTheBridgeProcessLiterally(t *testing.T) {
	t.Setenv("HARNESS_R112_SECRET", "expanded-secret")
	for _, v := range r112harnportLiterals {
		srv := newServer(t, "lit-token", func(*bridgetest.Turn, map[string]any) {})
		sandbox := newFakeSandbox(srv)
		h, err := CreateACP(testSettings(func(s *Settings) {
			s.Env = map[string]string{"R112_LITERAL": v}
			s.SessionMeta = map[string]any{"k": v}
		}))
		if err != nil {
			t.Fatal(err)
		}
		sess, err := h.DoStart(context.Background(), harness.StartOptions{
			SessionID: "lit-session", SessionWorkDir: "/workspace/user-project", SandboxSession: sandbox,
		})
		if err != nil {
			t.Fatal(err)
		}
		sandbox.mu.Lock()
		spawnEnv := sandbox.spawnEnvs[len(sandbox.spawnEnvs)-1]
		sandbox.mu.Unlock()
		_ = sess.DoDestroy(context.Background())
		var cfg struct{ SessionMeta map[string]string }
		if err := json.Unmarshal([]byte(spawnEnv[BridgeConfigurationEnv]), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.SessionMeta["k"] != v {
			t.Errorf("sessionMeta %q arrived as %q", v, cfg.SessionMeta["k"])
		}
		if got, ok := spawnEnv["R112_LITERAL"]; !ok || got != v {
			t.Errorf("env %q arrived as %q", v, got)
		}
	}
}
