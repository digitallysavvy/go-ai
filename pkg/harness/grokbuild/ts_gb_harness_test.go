package grokbuild

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/acp"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

func gbConfig(t *testing.T, s Settings) acp.Settings {
	t.Helper()
	cfg, err := BuildConfig(s)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// Go differences: the TS inline snapshot pins the mocked client version
// 0.0.0-test and settings.version 'v1'; Go asserts the client app name and
// its own version constant and has no version field. builtinToolNames is
// compared as a set (a Go map has no key order).
// TS: packages/harness-grok-build/src/grok-build-harness.test.ts :: createGrokBuild > enforces the Grok Build ACP agent
func TestTSGBEnforcesGrokBuildACPAgent(t *testing.T) {
	cfg := gbConfig(t, Settings{})
	if !reflect.DeepEqual(cfg.NonTextContentTypes, []acp.NonTextContentType{acp.NonTextContentImage}) ||
		!reflect.DeepEqual(cfg.WriteProtectedPaths, []string{".grok"}) || cfg.PrepareSandbox == nil || cfg.PermissionModeMapping != nil {
		t.Fatalf("nonText %v, writeProtected %v, prepareSandbox set %v, permissionModeMapping %v", cfg.NonTextContentTypes, cfg.WriteProtectedPaths, cfg.PrepareSandbox != nil, cfg.PermissionModeMapping)
	}
	if cfg.Source.Type != acp.SourceNPMLocked || !strings.Contains(cfg.Source.PnpmWorkspaceYAML, "'@xai-official/grok': true") {
		t.Fatalf("source = %+v", cfg.Source)
	}
	if cfg.ClientApp.Name != "ai-sdk-harness-grok-build" || cfg.HarnessID != "grok-build" || cfg.Executable != "grok" || !reflect.DeepEqual(cfg.Args, []string{"agent", "stdio"}) {
		t.Fatalf("clientApp %+v harnessID %q executable %q args %v", cfg.ClientApp, cfg.HarnessID, cfg.Executable, cfg.Args)
	}
	if cfg.Authentication == nil || cfg.Authentication.MethodID != "xai.api_key" || !reflect.DeepEqual(cfg.CredentialEnv, []string{"XAI_API_KEY"}) {
		t.Fatalf("authentication %+v credentialEnv %v", cfg.Authentication, cfg.CredentialEnv)
	}
	if cfg.InstructionMapping == nil || !reflect.DeepEqual(*cfg.InstructionMapping, acp.InstructionMapping{Type: acp.InstructionMappingFilesystem, FilePath: ".grok/AGENTS.md"}) {
		t.Fatalf("instructionMapping = %+v", cfg.InstructionMapping)
	}
	if cfg.OutputSchemaMapping == nil || !reflect.DeepEqual(cfg.OutputSchemaMapping.Path, []string{"outputSchema"}) {
		t.Fatalf("outputSchemaMapping = %+v", cfg.OutputSchemaMapping)
	}
	wantGateway := map[string]any{
		"GROK_CLIENT_NAME":      map[string]any{"$source": "client-app-name"},
		"GROK_CLIENT_VERSION":   map[string]any{"$source": "client-app-version"},
		"GROK_MODELS_BASE_URL":  map[string]any{"$source": "gateway-base-url", "ensureSuffix": "/v1"},
		"GROK_XAI_API_BASE_URL": map[string]any{"$source": "gateway-base-url", "ensureSuffix": "/v1"},
		"XAI_API_KEY":           map[string]any{"$source": "gateway-api-key"},
	}
	if cfg.ProviderAuthentication == nil || !reflect.DeepEqual(cfg.ProviderAuthentication.GatewayEnv, wantGateway) {
		t.Fatalf("providerAuthentication = %+v", cfg.ProviderAuthentication)
	}
	var names []string
	for n := range cfg.BuiltinTools {
		names = append(names, n)
	}
	sort.Strings(names)
	want := []string{"askUserQuestions", "bash", "edit", "grep", "webSearch", "write", "read_file", "list_dir", "kill_command_or_subagent", "todo_write",
		"get_command_or_subagent_output", "spawn_subagent", "scheduler_create", "scheduler_delete", "scheduler_list", "monitor", "search_tool", "use_tool",
		"workflow", "enter_plan_mode", "exit_plan_mode", "image_gen", "image_edit", "image_to_video", "reference_to_video"}
	sort.Strings(want)
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("builtin tool names = %v", names)
	}
	rule := func(host string, header, value string, transform map[string]string) []harness.RequestTransformation {
		return []harness.RequestTransformation{{
			Match: harness.RequestTransformationMatch{Host: host, Path: &harness.StringMatcher{StartsWith: "/v1"},
				Headers: []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: header}, Value: &harness.StringMatcher{Exact: value}}}},
			Transform: harness.RequestTransformationTransform{Headers: transform},
		}}
	}
	got, err := cfg.CredentialBrokeringErr(
		map[string]string{"XAI_API_KEY": "xai-secret", "GROK_XAI_API_BASE_URL": "https://api.x.ai/v1"},
		map[string]string{"XAI_API_KEY": "sandbox-xai-secret", "GROK_XAI_API_BASE_URL": "https://api.x.ai/v1"},
		map[string]string{"x-tenant": "acme"})
	if w := rule("api.x.ai", "Authorization", "Bearer sandbox-xai-secret", map[string]string{"x-tenant": "acme", "Authorization": "Bearer xai-secret"}); err != nil || !reflect.DeepEqual(got, w) {
		t.Fatalf("brokering = %+v, err %v, want %+v", got, err, w)
	}
	got, err = cfg.CredentialBrokeringErr(
		map[string]string{"XAI_API_KEY": "header.payload.host-signature", "GROK_XAI_API_BASE_URL": "https://cli-chat-proxy.grok.com/v1", "GROK_CLI_CHAT_PROXY_BASE_URL": "https://cli-chat-proxy.grok.com/v1"},
		map[string]string{"XAI_API_KEY": "sandbox-placeholder"}, nil)
	if w := rule("cli-chat-proxy.grok.com", "Authorization", "Bearer sandbox-placeholder", map[string]string{"Authorization": "Bearer header.payload.host-signature", "X-XAI-Token-Auth": "xai-grok-cli"}); err != nil || !reflect.DeepEqual(got, w) {
		t.Fatalf("chat proxy brokering = %+v, err %v, want %+v", got, err, w)
	}
}

// TS: packages/harness-grok-build/src/grok-build-harness.test.ts :: createGrokBuild > disables Claude and Cursor hook and MCP compatibility with auth %s
func TestTSGBDisablesClaudeAndCursorHookAndMCPCompatibility(t *testing.T) {
	for _, auth := range []harness.Authentication{{}, harness.AuthMode("direct"), harness.AuthMode("ai-gateway")} {
		cfg := gbConfig(t, Settings{Auth: auth})
		want := map[string]string{"GROK_CLAUDE_HOOKS_ENABLED": "false", "GROK_CLAUDE_MCPS_ENABLED": "false", "GROK_CURSOR_HOOKS_ENABLED": "false", "GROK_CURSOR_MCPS_ENABLED": "false"}
		if !reflect.DeepEqual(cfg.Env, want) {
			t.Fatalf("auth %+v: env = %v", auth, cfg.Env)
		}
		for name := range want {
			for _, f := range cfg.ForwardEnv {
				if f == name {
					t.Fatalf("auth %+v: forwardEnv contains %s", auth, name)
				}
			}
		}
		if cfg.SkillsDirectory != "" {
			t.Fatalf("auth %+v: skillsDirectory = %q", auth, cfg.SkillsDirectory)
		}
	}
}

// Go differences: functions cannot be compared, so credentialForwarding and
// mintBridgeToken are checked by calling the value the harness config holds.
// TS: packages/harness-grok-build/src/grok-build-harness.test.ts :: createGrokBuild > forwards user-configurable settings
func TestTSGBForwardsUserConfigurableSettings(t *testing.T) {
	endpoint := &harness.PortEndpoint{URL: "wss://sandbox.example/bridge"}
	reconnect := bridge.ReconnectOptions{MaxElapsed: 120 * time.Second, InitialDelay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}
	port, startup, hostDisconnect, keepAlive := 4319, 45000, 60000, 100
	cfg := gbConfig(t, Settings{
		Auth: harness.AuthMode("direct"),
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			return "ephemeral-" + o.Credential, nil
		},
		ReasoningEffort: ReasoningEffortHigh, Port: &port, PortEndpoint: endpoint, StartupTimeoutMS: &startup,
		HostDisconnectTimeoutMS: &hostDisconnect, Reconnect: &reconnect, KeepAliveMS: &keepAlive,
		MCPServers:      map[string]any{"external": map[string]any{"command": "external-mcp"}},
		MintBridgeToken: func(id string) string { return "token-for-" + id },
	})
	if cfg.Auth.Mode != "direct" || cfg.ModelMapping != (acp.ModelMapping{Type: acp.ModelMappingSessionModel, Path: "modelId"}) ||
		!reflect.DeepEqual(cfg.Args, []string{"agent", "--reasoning-effort", "high", "stdio"}) || cfg.Port != 4319 || cfg.PortEndpoint != endpoint ||
		cfg.StartupTimeout != 45*time.Second || cfg.HostDisconnectTimeout != 60*time.Second || cfg.Reconnect != reconnect || cfg.KeepAlive != 100*time.Millisecond ||
		!reflect.DeepEqual(cfg.MCPServers, map[string]any{"external": map[string]any{"command": "external-mcp"}}) {
		t.Fatalf("cfg = %+v", cfg)
	}
	if v, err := cfg.CredentialForwarding(context.Background(), harness.CredentialForwardingOptions{Credential: "c"}); err != nil || v != "ephemeral-c" {
		t.Fatalf("credentialForwarding = %q, %v", v, err)
	}
	if cfg.MintBridgeToken("sb") != "token-for-sb" { //nolint:staticcheck // the test covers the deprecated callback being forwarded, as TS
		t.Fatal("mintBridgeToken not forwarded")
	}
}

// TS: packages/harness-grok-build/src/grok-build-harness.test.ts :: createGrokBuild > configures reasoning effort without a model override
func TestTSGBConfiguresReasoningEffortWithoutModelOverride(t *testing.T) {
	cfg := gbConfig(t, Settings{ReasoningEffort: ReasoningEffortHigh})
	if !reflect.DeepEqual(cfg.Args, []string{"agent", "--reasoning-effort", "high", "stdio"}) ||
		cfg.ModelMapping != (acp.ModelMapping{Type: acp.ModelMappingSessionModel, Path: "modelId"}) {
		t.Fatalf("args %v modelMapping %+v", cfg.Args, cfg.ModelMapping)
	}
}

// TS: packages/harness-grok-build/src/grok-build-harness.test.ts :: createGrokBuild > delegates default model selection without a reasoning effort override
func TestTSGBDelegatesDefaultModelSelection(t *testing.T) {
	cfg := gbConfig(t, Settings{})
	if !reflect.DeepEqual(cfg.Args, []string{"agent", "stdio"}) || cfg.ModelMapping != (acp.ModelMapping{Type: acp.ModelMappingSessionModel, Path: "modelId"}) {
		t.Fatalf("args %v modelMapping %+v", cfg.Args, cfg.ModelMapping)
	}
}

// TS: packages/harness-grok-build/src/grok-build-harness.test.ts :: createGrokBuild > classifies Grok Build MCP tool calls from ACP metadata
func TestTSGBClassifiesMCPToolCallsFromACPMetadata(t *testing.T) {
	cfg := gbConfig(t, Settings{})
	if !cfg.IsMcpToolCall(acp.ToolCall{ToolCallID: "call-1", Title: "External MCP tool", Meta: map[string]any{"x.ai/tool": map[string]any{"namespace": "mcp"}}}) {
		t.Error("namespace mcp is not classified as MCP")
	}
	if cfg.IsMcpToolCall(acp.ToolCall{ToolCallID: "call-2", Title: "Unknown non-MCP tool", Meta: map[string]any{"x.ai/tool": map[string]any{"namespace": "custom"}}}) {
		t.Error("namespace custom is classified as MCP")
	}
}
