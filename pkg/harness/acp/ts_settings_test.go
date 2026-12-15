package acp

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Ports acp-v1-settings.test.ts `validateACPV1Settings`. Go validates in
// CreateACP, so each case builds the harness from the TS base settings.
func tsSettingsBase(mut ...func(*Settings)) Settings {
	s := Settings{
		HarnessID:    "example-acp",
		Source:       Source{Type: SourceNPMLocked, PackageJSON: "{\"dependencies\":{\"@example/acp-agent\":\"1.2.3\"}}\n", PnpmLockYAML: "lockfileVersion: '9.0'\n"},
		Executable:   "acp-agent",
		ForwardEnv:   []string{"PROVIDER_API_KEY", "SECOND_PROVIDER_API_KEY"},
		Env:          map[string]string{"PROVIDER_BASE_URL": "https://provider.example"},
		ModelMapping: ModelMapping{Type: ModelMappingSessionConfigOption, Path: "model"},

		IsMcpToolCall:       func(ToolCall) bool { return false },
		ResolveHostToolCall: func(ResolveHostToolCallOptions) *ResolvedHostToolCall { return nil },
	}
	for _, m := range mut {
		m(&s)
	}
	return s
}

func tsExpectSettingsError(t *testing.T, mut func(*Settings), want string) {
	t.Helper()
	h, err := CreateACP(tsSettingsBase(mut))
	if err == nil || h != nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func tsBrokering(env, sandboxEnv, headers map[string]string) []harness.RequestTransformation {
	return nil
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > accepts locked and install command sources
func TestTSSettingsAcceptsLockedAndInstallCommandSources(t *testing.T) {
	if _, err := CreateACP(tsSettingsBase()); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateACP(tsSettingsBase(func(s *Settings) {
		s.Source = Source{Type: SourceInstallCommand, Command: "curl https://example.com/install -fsS | bash"}
	})); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > requires credential environment and brokering together
func TestTSSettingsRequiresCredentialEnvironmentAndBrokeringTogether(t *testing.T) {
	const want = "credentialEnv and credentialBrokering must be configured together"
	tsExpectSettingsError(t, func(s *Settings) { s.CredentialEnv = []string{"THIRD_API_KEY"} }, want)
	tsExpectSettingsError(t, func(s *Settings) { s.CredentialBrokering = tsBrokering }, want)
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > reserves the harness tools MCP server name
func TestTSSettingsReservesHarnessToolsMCPServerName(t *testing.T) {
	tsExpectSettingsError(t, func(s *Settings) { s.MCPServers = map[string]any{"ai-sdk-harness-tools": map[string]any{}} }, "is reserved for HarnessAgent tools")
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > requires a kebab-case harness id
func TestTSSettingsRequiresKebabCaseHarnessID(t *testing.T) {
	tsExpectSettingsError(t, func(s *Settings) { s.HarnessID = "Example ACP" }, "stable kebab-case identifier")
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > requires tool call classification and host tool resolution callbacks
func TestTSSettingsRequiresToolCallCallbacks(t *testing.T) {
	tsExpectSettingsError(t, func(s *Settings) { s.IsMcpToolCall = nil }, "ACP isMcpToolCall must be a function.")
	tsExpectSettingsError(t, func(s *Settings) { s.ResolveHostToolCall = nil }, "ACP resolveHostToolCall must be a function.")
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > rejects empty locked artifacts and install commands
func TestTSSettingsRejectsEmptyLockedArtifactsAndInstallCommands(t *testing.T) {
	tsExpectSettingsError(t, func(s *Settings) { s.Source.PackageJSON = "" }, "source.packageJson must not be empty")
	tsExpectSettingsError(t, func(s *Settings) { s.Source.PnpmLockYAML = "" }, "source.pnpmLockYaml must not be empty")
	// Go idiom: PnpmWorkspaceYAML is a string whose zero value means absent, so
	// the TS present-but-empty pnpmWorkspaceYaml sub-assertion has no Go form.
	tsExpectSettingsError(t, func(s *Settings) { s.Source = Source{Type: SourceInstallCommand, Command: "  \n"} }, "source.command must not be empty")
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > requires a bare executable name
func TestTSSettingsRequiresBareExecutableName(t *testing.T) {
	tsExpectSettingsError(t, func(s *Settings) { s.Executable = "bin/acp-agent" }, "bare command name without a path")
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > rejects invalid environment-variable names and values
func TestTSSettingsRejectsInvalidEnvironmentVariableNamesAndValues(t *testing.T) {
	const bad = "environment variable name is invalid"
	tsExpectSettingsError(t, func(s *Settings) { s.ForwardEnv = []string{"not-an-environment-variable"} }, bad)
	tsExpectSettingsError(t, func(s *Settings) {
		s.CredentialEnv = []string{"not-an-environment-variable"}
		s.CredentialBrokering = tsBrokering
	}, bad)
	tsExpectSettingsError(t, func(s *Settings) { s.Env = map[string]string{"not-an-environment-variable": "value"} }, bad)
	tsExpectSettingsError(t, func(s *Settings) { s.Env = map[string]string{"PROVIDER_BASE_URL": "a\x00b"} }, "contains NUL")
}

// TS: packages/harness-acp/src/v1/acp-v1-settings.test.ts :: validateACPV1Settings > requires every environment key to be configured once
func TestTSSettingsRequiresEveryEnvironmentKeyConfiguredOnce(t *testing.T) {
	tsExpectSettingsError(t, func(s *Settings) { s.Env = map[string]string{"PROVIDER_API_KEY": "not-secret"} }, "cannot be configured in both forwardEnv and env")
	tsExpectSettingsError(t, func(s *Settings) {
		s.CredentialEnv = []string{"PROVIDER_API_KEY"}
		s.CredentialBrokering = tsBrokering
	}, "cannot be configured in both forwardEnv and credentialEnv")
	tsExpectSettingsError(t, func(s *Settings) {
		s.CredentialEnv = []string{"PROVIDER_BASE_URL"}
		s.CredentialBrokering = tsBrokering
	}, "cannot be configured in both credentialEnv and env")
}
