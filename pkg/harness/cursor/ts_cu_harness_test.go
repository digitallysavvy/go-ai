package cursor

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/acp"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// Go differences: the TS inline snapshot pins the mocked client version
// 0.0.0-test and settings.version 'v1'; Go asserts the client app name and
// has no version field. builtinToolNames is compared as a set (a Go map has
// no key order).
// TS: packages/harness-cursor/src/cursor-harness.test.ts :: createCursor > enforces the Cursor ACP agent
func TestTSCUEnforcesCursorACPAgent(t *testing.T) {
	cfg := BuildConfig(Settings{})
	if !reflect.DeepEqual(cfg.NonTextContentTypes, []acp.NonTextContentType{acp.NonTextContentImage}) || !reflect.DeepEqual(cfg.WriteProtectedPaths, []string{".cursor"}) {
		t.Fatalf("nonText %v writeProtected %v", cfg.NonTextContentTypes, cfg.WriteProtectedPaths)
	}
	if cfg.HarnessID != "cursor" || cfg.ClientApp.Name != "ai-sdk-harness-cursor" || cfg.Executable != "agent" ||
		!reflect.DeepEqual(cfg.Args, []string{"--disable-auto-update", "--disable-project-configs", "acp"}) ||
		!reflect.DeepEqual(cfg.CredentialEnv, []string{"CURSOR_API_KEY"}) || cfg.Authentication != nil || cfg.ProviderAuthentication != nil {
		t.Fatalf("harnessID %q clientApp %+v executable %q args %v credentialEnv %v authentication %+v providerAuthentication %+v",
			cfg.HarnessID, cfg.ClientApp, cfg.Executable, cfg.Args, cfg.CredentialEnv, cfg.Authentication, cfg.ProviderAuthentication)
	}
	if cfg.Source.Type != acp.SourceInstallCommand || cfg.Source.Command != "curl https://cursor.com/install -fsS | bash" {
		t.Fatalf("source = %+v", cfg.Source)
	}
	var names []string
	for n := range cfg.BuiltinTools {
		names = append(names, n)
	}
	sort.Strings(names)
	want := []string{"bash", "delete", "glob", "grep", "read", "write", "updateTodos", "readTodos", "edit", "ls", "readLints", "semanticSearch", "createPlan",
		"webSearch", "task", "listMcpResources", "readMcpResource", "applyAgentDiff", "fetch", "switchMode", "generateImage", "recordScreen", "computerUse",
		"writeShellStdin", "reflect", "setupVmEnvironment", "replaceEnv", "startGrindExecution", "startGrindPlanning", "webFetch", "reportBugfixResults"}
	sort.Strings(want)
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("builtin tool names = %v", names)
	}
	w := cfg.BuiltinTools["write"]
	if w.Title != "Write" || w.NativeName != "writeToolCall" || w.ToolUseKind != "edit" {
		t.Fatalf("write = %+v", w)
	}
	if wantSchema := map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"}}; !reflect.DeepEqual(w.Parameters, wantSchema) {
		t.Fatalf("write schema = %#v", w.Parameters)
	}
	got := cfg.CredentialBrokering(map[string]string{"CURSOR_API_KEY": "cursor-secret"}, map[string]string{"CURSOR_API_KEY": "sandbox-cursor-secret"}, nil)
	wantRule := []harness.RequestTransformation{{
		Match: harness.RequestTransformationMatch{Host: "api2.cursor.sh", Path: &harness.StringMatcher{Exact: "/auth/exchange_user_api_key"}, Method: []string{"POST"},
			Headers: []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: "Authorization"}, Value: &harness.StringMatcher{Exact: "Bearer sandbox-cursor-secret"}}}},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{"Authorization": "Bearer cursor-secret"}},
	}}
	if !reflect.DeepEqual(got, wantRule) {
		t.Fatalf("brokering = %+v, want %+v", got, wantRule)
	}
	if empty := cfg.CredentialBrokering(map[string]string{}, nil, nil); len(empty) != 0 {
		t.Fatalf("empty env brokering = %+v", empty)
	}
	if cfg.ModelMapping != (acp.ModelMapping{Type: acp.ModelMappingSessionConfigOption, Path: "model"}) {
		t.Fatalf("modelMapping = %+v", cfg.ModelMapping)
	}
	if wantCaps := map[string]any{"subagents": true, "_meta": map[string]any{"parameterizedModelPicker": true, "subagents": true}}; !reflect.DeepEqual(cfg.ClientCapabilities, wantCaps) {
		t.Fatalf("clientCapabilities = %+v", cfg.ClientCapabilities)
	}
	if !reflect.DeepEqual(cfg.CustomExtensionMethods, []string{"cursor/task"}) {
		t.Fatalf("customExtensionMethods = %v", cfg.CustomExtensionMethods)
	}
}

// Go differences: functions cannot be compared, so credentialForwarding and
// mintBridgeToken are checked by calling the value the config holds.
// TS: packages/harness-cursor/src/cursor-harness.test.ts :: createCursor > forwards user-configurable settings
func TestTSCUForwardsUserConfigurableSettings(t *testing.T) {
	endpoint := &harness.PortEndpoint{URL: "wss://sandbox.example/bridge"}
	reconnect := bridge.ReconnectOptions{MaxElapsed: 120 * time.Second, InitialDelay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}
	port, startup, hostDisconnect, keepAlive := 4319, 45000, 60000, 100
	cfg := BuildConfig(Settings{
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			return "ephemeral-" + o.Credential, nil
		},
		Port: &port, PortEndpoint: endpoint, StartupTimeoutMS: &startup, HostDisconnectTimeoutMS: &hostDisconnect,
		Reconnect: &reconnect, KeepAliveMS: &keepAlive,
		MCPServers:      map[string]any{"external": map[string]any{"command": "external-mcp"}},
		MintBridgeToken: func(id string) string { return "token-for-" + id },
	})
	if cfg.Port != 4319 || cfg.PortEndpoint != endpoint || cfg.StartupTimeout != 45*time.Second || cfg.HostDisconnectTimeout != 60*time.Second ||
		cfg.Reconnect != reconnect || cfg.KeepAlive != 100*time.Millisecond || !reflect.DeepEqual(cfg.MCPServers, map[string]any{"external": map[string]any{"command": "external-mcp"}}) {
		t.Fatalf("cfg = %+v", cfg)
	}
	if v, err := cfg.CredentialForwarding(context.Background(), harness.CredentialForwardingOptions{Credential: "c"}); err != nil || v != "ephemeral-c" {
		t.Fatalf("credentialForwarding = %q, %v", v, err)
	}
	if cfg.MintBridgeToken("sb") != "token-for-sb" { //nolint:staticcheck // the deprecated setting is still forwarded (ACP warns)
		t.Fatal("mintBridgeToken not forwarded")
	}
}

// TS: packages/harness-cursor/src/cursor-harness.test.ts :: createCursor > accepts auto auth without warning
func TestTSCUAcceptsAutoAuthWithoutWarning(t *testing.T) {
	called := false
	orig := Warn
	Warn = func(string) { called = true }
	t.Cleanup(func() { Warn = orig })
	cfg := BuildConfig(Settings{Auth: harness.AuthMode("auto")})
	if called || cfg.Auth.Mode != "auto" || cfg.ProviderAuthentication != nil {
		t.Fatalf("warned %v, auth %+v, providerAuthentication %+v", called, cfg.Auth, cfg.ProviderAuthentication)
	}
}
