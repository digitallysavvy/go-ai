package githubcopilot

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/acp"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func gcConfig(t *testing.T, s Settings) acp.Settings {
	t.Helper()
	cfg, err := BuildConfig(s)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func gcBearer(host, scheme, placeholder, secret string) harness.RequestTransformation {
	return harness.RequestTransformation{
		Match: harness.RequestTransformationMatch{Host: host, Headers: []harness.KeyValueMatcher{{
			Key: &harness.StringMatcher{Exact: "Authorization"}, Value: &harness.StringMatcher{Exact: scheme + " " + placeholder},
		}}},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{"Authorization": scheme + " " + secret}},
	}
}

func gcContains(list []harness.RequestTransformation, want harness.RequestTransformation) bool {
	for _, tr := range list {
		if reflect.DeepEqual(tr, want) {
			return true
		}
	}
	return false
}

// Go differences: the TS inline snapshot pins the mocked client version
// 0.0.0-test and settings.version 'v1'; Go asserts the client app name and its
// own version constant and has no version field (that assertion is not made).
// builtinToolNames is compared as a set (a Go map has no key order).
// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > configures the GitHub Copilot ACP agent
func TestTSGCConfiguresACPAgent(t *testing.T) {
	cfg := gcConfig(t, Settings{})
	if !reflect.DeepEqual(cfg.NonTextContentTypes, []acp.NonTextContentType{acp.NonTextContentImage}) {
		t.Errorf("nonTextContentTypes = %v", cfg.NonTextContentTypes)
	}
	wantProtected := []string{".github/hooks", ".github/mcp.json", ".github/copilot", ".github/skills", ".github/agents", ".github/extensions", ".claude", ".mcp.json", ".vscode/mcp.json"}
	if !reflect.DeepEqual(cfg.WriteProtectedPaths, wantProtected) {
		t.Errorf("writeProtectedPaths = %v", cfg.WriteProtectedPaths)
	}
	if !reflect.DeepEqual(cfg.Args, []string{"--acp", "--stdio", "--no-auto-update"}) {
		t.Errorf("args = %v", cfg.Args)
	}
	var names []string
	for k := range cfg.BuiltinTools {
		names = append(names, k)
	}
	wantTools := []string{"bash", "read_bash", "stop_bash", "list_bash", "view", "create", "edit", "web_fetch", "skill", "sql", "read_agent", "list_agents", "write_agent", "grep", "glob", "task"}
	if len(names) != len(wantTools) {
		t.Errorf("builtin tool names = %v", names)
	}
	for _, n := range wantTools {
		if _, ok := cfg.BuiltinTools[n]; !ok {
			t.Errorf("missing builtin tool %q", n)
		}
	}
	if cfg.ClientApp.Name != "ai-sdk-harness-github-copilot" || cfg.ClientApp.Version != ClientAppVersion {
		t.Errorf("clientApp = %+v", cfg.ClientApp)
	}
	if !reflect.DeepEqual(cfg.CredentialEnv, []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"}) || cfg.Executable != "copilot" ||
		!reflect.DeepEqual(cfg.ForwardEnv, []string{"COPILOT_GH_HOST", "GH_HOST"}) || cfg.HarnessID != "github-copilot" {
		t.Errorf("credentialEnv/executable/forwardEnv/harnessId = %v %q %v %q", cfg.CredentialEnv, cfg.Executable, cfg.ForwardEnv, cfg.HarnessID)
	}
	if cfg.ResolveAuthenticationEnvironment == nil || cfg.CredentialBrokering == nil {
		t.Error("authentication resolver or credential brokering missing")
	}
	if cfg.ModelMapping.Type != acp.ModelMappingSessionConfigOption || cfg.ModelMapping.Path != "model" {
		t.Errorf("modelMapping = %+v", cfg.ModelMapping)
	}
	wantGateway := map[string]any{
		"COPILOT_MODEL":             "openai/gpt-5.5",
		"COPILOT_PROVIDER_API_KEY":  map[string]any{"$source": "gateway-api-key"},
		"COPILOT_PROVIDER_BASE_URL": map[string]any{"$source": "gateway-base-url", "ensureSuffix": "/v1"},
		"COPILOT_PROVIDER_HEADERS":  map[string]any{"$source": "client-app", "prefix": "x-client-app: "},
		"COPILOT_PROVIDER_TYPE":     "openai",
		"COPILOT_PROVIDER_WIRE_API": "responses",
	}
	if cfg.ProviderAuthentication == nil || !reflect.DeepEqual(cfg.ProviderAuthentication.GatewayEnv, wantGateway) {
		t.Errorf("providerAuthentication = %+v", cfg.ProviderAuthentication)
	}
	if cfg.SkillsDirectory != ".copilot/skills" {
		t.Errorf("skillsDirectory = %q", cfg.SkillsDirectory)
	}
	if cfg.Source.Type != acp.SourceNPMLocked || !strings.Contains(cfg.Source.PnpmWorkspaceYAML, "'@github/copilot") {
		t.Errorf("source = %+v", cfg.Source)
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > brokers GitHub credentials using their sandbox placeholders
func TestTSGCBrokersGitHubCredentialsWithPlaceholders(t *testing.T) {
	cfg := gcConfig(t, Settings{})
	got := cfg.CredentialBrokering(
		map[string]string{"COPILOT_GITHUB_TOKEN": "github-secret", "GH_TOKEN": "second-github-secret"},
		map[string]string{"COPILOT_GITHUB_TOKEN": "copilot-placeholder", "GH_TOKEN": "gh-placeholder"},
		nil,
	)
	for _, want := range []harness.RequestTransformation{
		gcBearer("github.com", "Bearer", "copilot-placeholder", "github-secret"),
		gcBearer("*.github.com", "token", "gh-placeholder", "second-github-secret"),
	} {
		if !gcContains(got, want) {
			t.Errorf("transformations lack %+v:\n%+v", want, got)
		}
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > brokers the AI Gateway provider credential
func TestTSGCBrokersAIGatewayProviderCredential(t *testing.T) {
	cfg := gcConfig(t, Settings{})
	got := cfg.CredentialBrokering(
		map[string]string{"COPILOT_PROVIDER_API_KEY": "gateway-secret", "COPILOT_PROVIDER_BASE_URL": "https://gateway.example/v1"},
		map[string]string{"COPILOT_PROVIDER_API_KEY": "gateway-placeholder", "COPILOT_PROVIDER_BASE_URL": "https://gateway.example/v1"},
		map[string]string{"x-tenant": "acme"},
	)
	want := harness.RequestTransformation{
		Match: harness.RequestTransformationMatch{
			Host: "gateway.example", Path: &harness.StringMatcher{StartsWith: "/v1"},
			Headers: []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: "Authorization"}, Value: &harness.StringMatcher{Exact: "Bearer gateway-placeholder"}}},
		},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{"x-tenant": "acme", "Authorization": "Bearer gateway-secret"}},
	}
	if !gcContains(got, want) {
		t.Fatalf("transformations lack %+v:\n%+v", want, got)
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > applies headers to direct Copilot model request routes
func TestTSGCAppliesHeadersToDirectCopilotRoutes(t *testing.T) {
	cfg := gcConfig(t, Settings{Auth: harness.AuthMode(harness.AuthModeDirect)})
	got := cfg.CredentialBrokering(map[string]string{}, nil, map[string]string{"x-tenant": "acme"})
	want := []harness.RequestTransformation{
		{Match: harness.RequestTransformationMatch{Host: "githubcopilot.com"}, Transform: harness.RequestTransformationTransform{Headers: map[string]string{"x-tenant": "acme"}}},
		{Match: harness.RequestTransformationMatch{Host: "*.githubcopilot.com"}, Transform: harness.RequestTransformationTransform{Headers: map[string]string{"x-tenant": "acme"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("transformations = %+v, want %+v", got, want)
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > exposes host tools through an HTTP MCP server
func TestTSGCExposesHostToolsThroughHTTPMCPServer(t *testing.T) {
	if got := gcConfig(t, Settings{}).HostToolMCPTransport; got != acp.HostToolMCPHTTP {
		t.Fatalf("hostToolMcpTransport = %q, want http", got)
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > routes instructions to the home-directory copilot-instructions.md file
func TestTSGCRoutesInstructionsToHomeInstructionsFile(t *testing.T) {
	got := gcConfig(t, Settings{}).InstructionMapping
	if got == nil || !reflect.DeepEqual(*got, acp.InstructionMapping{Type: acp.InstructionMappingFilesystem, FilePath: ".copilot/copilot-instructions.md"}) {
		t.Fatalf("instructionMapping = %+v", got)
	}
}

// Go differences: durations are time.Duration (the TS milliseconds), and the
// deprecated mintBridgeToken is compared by calling the forwarded function
// (functions are not comparable); reconnect/portEndpoint are compared by value.
// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > forwards launch and bridge settings
func TestTSGCForwardsLaunchAndBridgeSettings(t *testing.T) {
	var calls []harness.CredentialForwardingOptions
	forwarding := func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
		calls = append(calls, o)
		return o.Credential, nil
	}
	mint := func(sandboxID string) string { return sandboxID }
	mcpServers := map[string]any{"docs": map[string]any{"url": "https://mcp.example"}}
	portEndpoint := &harness.PortEndpoint{URL: "wss://sandbox.example/bridge"}
	reconnect := bridge.ReconnectOptions{MaxElapsed: 120 * time.Second, InitialDelay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}
	port, startup, disconnect, keepAlive := 4319, 45_000, 60_000, 100
	cfg := gcConfig(t, Settings{
		Auth: harness.AuthMode(harness.AuthModeDirect), CredentialForwarding: forwarding, ReasoningEffort: ReasoningEffortHigh,
		MCPServers: mcpServers, Port: &port, PortEndpoint: portEndpoint, StartupTimeoutMS: &startup,
		HostDisconnectTimeoutMS: &disconnect, Reconnect: &reconnect, KeepAliveMS: &keepAlive, MintBridgeToken: mint,
	})
	if cfg.Auth.Mode != harness.AuthModeDirect {
		t.Errorf("auth = %+v", cfg.Auth)
	}
	if !reflect.DeepEqual(cfg.Args, []string{"--acp", "--stdio", "--no-auto-update", "--reasoning-effort=high"}) {
		t.Errorf("args = %v", cfg.Args)
	}
	if !reflect.DeepEqual(cfg.MCPServers, mcpServers) || cfg.Port != 4319 || !reflect.DeepEqual(cfg.PortEndpoint, portEndpoint) {
		t.Errorf("mcpServers/port/portEndpoint = %v %d %+v", cfg.MCPServers, cfg.Port, cfg.PortEndpoint)
	}
	if cfg.StartupTimeout != 45*time.Second || cfg.HostDisconnectTimeout != 60*time.Second || cfg.Reconnect != reconnect || cfg.KeepAlive != 100*time.Millisecond {
		t.Errorf("startup/hostDisconnect/reconnect/keepAlive = %v %v %+v %v", cfg.StartupTimeout, cfg.HostDisconnectTimeout, cfg.Reconnect, cfg.KeepAlive)
	}
	if cfg.MintBridgeToken == nil || cfg.MintBridgeToken("sbx-1") != "sbx-1" { //nolint:staticcheck // the deprecated setting is still forwarded (ACP warns)
		t.Error("mintBridgeToken not forwarded")
	}
	if _, err := cfg.CredentialForwarding(context.Background(), harness.CredentialForwardingOptions{Credential: "real-credential", EnvironmentVariableName: "COPILOT_GITHUB_TOKEN"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []harness.CredentialForwardingOptions{{Credential: "real-credential", EnvironmentVariableName: "COPILOT_GITHUB_TOKEN"}}) {
		t.Errorf("credentialForwarding calls = %+v", calls)
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > encodes the %s reasoning effort
func TestTSGCEncodesReasoningEffort(t *testing.T) {
	for _, effort := range []ReasoningEffort{ReasoningEffortNone, ReasoningEffortMinimal, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh, ReasoningEffortMax} {
		t.Run(string(effort), func(t *testing.T) {
			args := gcConfig(t, Settings{ReasoningEffort: effort}).Args
			want := "--reasoning-effort=" + string(effort)
			for _, a := range args {
				if a == want {
					return
				}
			}
			t.Fatalf("args = %v, want to contain %q", args, want)
		})
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > classifies built-in and configured MCP title prefixes
func TestTSGCClassifiesMCPTitlePrefixes(t *testing.T) {
	cfg := gcConfig(t, Settings{MCPServers: map[string]any{"docs": map[string]any{"command": "docs-mcp"}}})
	for _, c := range []struct {
		id, title string
		want      bool
	}{
		{"github", "github-mcp-server-search_code", true},
		{"configured", "docs-search", true},
		{"native", "Viewing README.md", false},
	} {
		if got := cfg.IsMcpToolCall(acp.ToolCall{ToolCallID: c.id, Title: c.title}); got != c.want {
			t.Errorf("isMcpToolCall(%q) = %v, want %v", c.title, got, c.want)
		}
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: createGitHubCopilot > uses loose schemas for captured Copilot tool inputs
func TestTSGCUsesLooseSchemasForCapturedToolInputs(t *testing.T) {
	cfg := gcConfig(t, Settings{})
	for name, input := range map[string]map[string]any{
		"bash": {"command": "pwd", "description": "Print the working directory", "mode": "async", "futureField": true},
		"task": {"name": "review", "prompt": "Review this repository", "agent_type": "code-review", "description": "Review code", "context_tier": "long_context", "mode": "background"},
	} {
		bt, ok := cfg.BuiltinTools[name]
		if !ok {
			t.Fatalf("no builtin tool %q", name)
		}
		if err := schema.NewSimpleJSONSchema(bt.Tool.Parameters.(map[string]any)).Validator().Validate(input); err != nil {
			t.Errorf("%s: validate(%v) = %v, want success", name, input, err)
		}
	}
}

func gcResolve(tc acp.ToolCall) *acp.ResolvedHostToolCall {
	return gcConfigNoT().ResolveHostToolCall(acp.ResolveHostToolCallOptions{ToolCall: tc, ServerName: "ai-sdk-harness-tools", ToolNames: []string{"get_weather"}})
}

func gcConfigNoT() acp.Settings {
	cfg, err := BuildConfig(Settings{})
	if err != nil {
		panic(err)
	}
	return cfg
}

// Go difference: ToolKind and ToolCallStatus are typed strings.
// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: resolveHostToolCall > resolves the captured host tool call update
func TestTSGCResolveHostToolCallResolvesCapturedUpdate(t *testing.T) {
	got := gcResolve(acp.ToolCall{ToolCallID: "call-1", Title: "ai-sdk-harness-tools-get_weather", Kind: "read", Status: "pending", RawInput: map[string]any{"city": "Austin"}})
	if got == nil || got.ToolName != "get_weather" || !reflect.DeepEqual(got.Input, map[string]any{"city": "Austin"}) {
		t.Fatalf("resolved = %+v, want {get_weather {city: Austin}}", got)
	}
}

// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: resolveHostToolCall > does not resolve the shortened permission request title
func TestTSGCResolveHostToolCallIgnoresShortenedPermissionTitle(t *testing.T) {
	if got := gcResolve(acp.ToolCall{ToolCallID: "call-1", Title: "get_weather", RawInput: map[string]any{"city": "Austin"}}); got != nil {
		t.Fatalf("resolved = %+v, want nil", got)
	}
}

// Go difference: the TS `rawInput: null` row is a nil RawInput.
// TS: packages/harness-github-copilot/src/github-copilot-harness.test.ts :: resolveHostToolCall > does not resolve a mismatched tool call: %j
func TestTSGCResolveHostToolCallIgnoresMismatchedCalls(t *testing.T) {
	for _, tc := range []acp.ToolCall{
		{ToolCallID: "call-1", Title: "github-mcp-server-get_weather", RawInput: map[string]any{"city": "Austin"}},
		{ToolCallID: "call-1", Title: "ai-sdk-harness-tools-get_weather", Name: "get_weather", RawInput: map[string]any{"city": "Austin"}},
		{ToolCallID: "call-1", Title: "ai-sdk-harness-tools-get_weather", RawInput: nil},
	} {
		if got := gcResolve(tc); got != nil {
			t.Errorf("gcResolve(%+v) = %+v, want nil", tc, got)
		}
	}
}
