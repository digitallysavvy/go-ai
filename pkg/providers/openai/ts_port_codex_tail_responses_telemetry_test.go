package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > %s supplies telemetry redaction for configuration and raw bodies
func TestTSPortCodexTailResponsesToolTelemetry(t *testing.T) {
	secret := p8FakeKey("test-", "secret")
	tools := []struct {
		name string
		tool types.Tool
	}{
		{"codeInterpreter", openaitool.CodeInterpreter(openaitool.CodeInterpreterConfig{Container: openaitool.CodeInterpreterContainer{
			NetworkPolicy: &openaitool.CodeInterpreterNetworkPolicy{Type: "allowlist", AllowedDomains: []string{"example.com"}, DomainSecrets: []openaitool.CodeInterpreterDomainSecret{{Domain: "example.com", Name: "KEY", Value: secret}}},
		}})},
		{"shell", responses.NewShellTool(responses.WithShellEnvironment(responses.ShellEnvironment{
			Type: "container_auto", NetworkPolicy: &responses.ShellNetworkPolicy{Type: "allowlist", AllowedDomains: []string{"example.com"}, DomainSecrets: []responses.ShellDomainSecret{{Domain: "example.com", Name: "KEY", Value: secret}}},
		}))},
		{"mcp", openaitool.MCP(openaitool.MCPConfig{ServerLabel: "remote", ServerURL: "https://example.com", Authorization: secret, Headers: map[string]string{"X-Key": secret}})},
	}
	encode := func(t *testing.T, v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, tc := range tools {
		t.Run(tc.name, func(t *testing.T) {
			tool := tc.tool
			tool.Name = "renamed"
			beforeArgs := encode(t, tool.ProviderArgs)
			wire, err := responses.PrepareToolsWithError([]types.Tool{tool})
			if err != nil {
				t.Fatal(err)
			}
			beforeBody := encode(t, map[string]any{"tools": wire})
			if !strings.Contains(beforeArgs, secret) || !strings.Contains(beforeBody, secret) {
				t.Fatal("tool args and request body must retain the test secret before telemetry")
			}
			opts := &telemetry.Options{}
			cfg := telemetry.FilterEvent(telemetry.LanguageModelCallStartEvent{Tools: []types.Tool{tool}}, opts)
			redactedTools, ok := cfg.Tools.([]types.Tool)
			if !ok || len(redactedTools) != 1 {
				t.Fatalf("redacted configuration has type %T", cfg.Tools)
			}
			redactedArgs := encode(t, redactedTools[0].ProviderArgs)
			step := telemetry.FilterEvent(telemetry.TelemetryStepEndEvent{Request: types.StepRequest{Body: beforeBody}}, opts)
			redactedBody, ok := step.Request.Body.(string)
			if !ok {
				t.Fatalf("redacted body has type %T", step.Request.Body)
			}
			for _, pair := range [][2]string{{beforeArgs, redactedArgs}, {beforeBody, redactedBody}} {
				if pair[1] != strings.ReplaceAll(pair[0], secret, "[redacted]") {
					t.Error("telemetry redaction changed fields other than the expected credentials or left them unredacted")
				}
			}
			if encode(t, tool.ProviderArgs) != beforeArgs {
				t.Error("telemetry changed original configuration")
			}
		})
	}
}
