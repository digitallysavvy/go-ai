package claudecode_test

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
)

// ccMatchObject is vitest toMatchObject: every key of want is present in got
// with a recursively matching value (arrays match element-wise, same length).
func ccMatchObject(t *testing.T, got map[string]any, want any) {
	t.Helper()
	b, _ := json.Marshal(want)
	var w any
	_ = json.Unmarshal(b, &w)
	if !ccSubset(any(got), w) {
		gb, _ := json.Marshal(got)
		t.Fatalf("start frame %s\n does not match %s", gb, b)
	}
}

func ccSubset(got, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range w {
			if gv, ok := g[k]; !ok || !ccSubset(gv, v) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !ccSubset(g[i], w[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(got, want)
}

// startPrompt starts a session with startOpts and runs one prompt turn, then
// returns the latest start frame (TS lastStart()).
func (sc *ccScenario) startPrompt(startOpts harness.StartOptions, ts harness.TurnSettings, text string) map[string]any {
	sc.t.Helper()
	sess := sc.start(startOpts)
	sc.prompt(sess, text, ts)
	return sc.lastStart()
}

func ccBool(b bool) *bool        { return &b }
func ccFloat(f float64) *float64 { return &f }

// Start-frame configuration cases of claude-code-harness.test.ts: the settings
// given to createClaudeCode reach the `start` frame the bridge receives.
func TestTSCCStartFrameConfiguration(t *testing.T) {
	cases := []ccCase{
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends the per-turn model to the CLI
		{name: "sends the per-turn model to the CLI", run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{Model: "agent-model"}, "Hello"), map[string]any{"model": "agent-model"})
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends configured subagent activity options to the bridge
		{name: "sends configured subagent activity options to the bridge", settings: claudecode.Settings{AgentProgressSummaries: true, ForwardSubagentText: true}, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "Hello"), map[string]any{"agentProgressSummaries": true, "forwardSubagentText": true})
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sets the client app for AI Gateway auth
		{name: "sets the client app for AI Gateway auth", settings: claudecode.Settings{Auth: harness.AuthEnvironment(map[string]string{"AI_GATEWAY_API_KEY": "gateway-key"})}, run: func(t *testing.T, sc *ccScenario) {
			start := sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "Hello")
			env, _ := start["env"].(map[string]any)
			// TS mocks the package version as 0.0.0-test; Go has the embedded release version.
			if app, _ := env["CLAUDE_AGENT_SDK_CLIENT_APP"].(string); !regexp.MustCompile(`^ai-sdk-harness-claude-code/\d+\.\d+\.\d+$`).MatchString(app) {
				t.Fatalf("CLAUDE_AGENT_SDK_CLIENT_APP = %v", env["CLAUDE_AGENT_SDK_CLIENT_APP"])
			}
			spawn := sc.sandbox.spawnEnvs[0]
			if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(spawn["BRIDGE_AUTH_PUBLIC_KEY"]) {
				t.Fatalf("BRIDGE_AUTH_PUBLIC_KEY = %q", spawn["BRIDGE_AUTH_PUBLIC_KEY"])
			}
			if _, ok := spawn["BRIDGE_CHANNEL_TOKEN"]; ok {
				t.Fatal("BRIDGE_CHANNEL_TOKEN reached the sandbox env")
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > does not set the client app for direct Anthropic auth
		{name: "does not set the client app for direct Anthropic auth", settings: claudecode.Settings{Auth: harness.AuthEnvironment(map[string]string{"ANTHROPIC_API_KEY": "anthropic-key"})}, run: func(t *testing.T, sc *ccScenario) {
			sc.start(harness.StartOptions{})
			if _, ok := sc.sandbox.spawnEnvs[0]["CLAUDE_AGENT_SDK_CLIENT_APP"]; ok {
				t.Fatalf("spawn env has CLAUDE_AGENT_SDK_CLIENT_APP: %v", sc.sandbox.spawnEnvs[0])
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends the thinking configuration and effort to the bridge
		{name: "sends the thinking configuration and effort to the bridge", settings: claudecode.Settings{Thinking: &claudecode.ThinkingConfig{Type: "enabled", Display: "omitted"}, Effort: "max"}, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "think about this"), map[string]any{"thinking": map[string]any{"type": "enabled", "display": "omitted"}, "effort": "max"})
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends additional directories, strict MCP config, and the budget limit to the bridge
		{name: "sends additional directories, strict MCP config, and the budget limit to the bridge", settings: claudecode.Settings{AdditionalDirectories: []string{"/vercel/sandbox/shared"}, StrictMCPConfig: ccBool(true), MaxBudgetUSD: ccFloat(0.5)}, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "hello"), map[string]any{"additionalDirectories": []any{"/vercel/sandbox/shared"}, "strictMcpConfig": true, "maxBudgetUsd": 0.5})
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends configured MCP servers to the bridge
		{name: "sends configured MCP servers to the bridge", settings: claudecode.Settings{MCPServers: map[string]any{"context7": map[string]any{"type": "http", "url": "https://mcp.context7.com/mcp"}}}, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "Use Context7."), map[string]any{"mcpServers": map[string]any{"context7": map[string]any{"type": "http", "url": "https://mcp.context7.com/mcp"}}})
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends skill overrides and host tool hints to the bridge
		{name: "sends skill overrides and host tool hints to the bridge", settings: claudecode.Settings{
			SkillOverrides: map[string]claudecode.SkillOverride{"update-config": "off", "fewer-permission-prompts": "off", "init": "off"},
			ToolHints:      map[string]claudecode.ToolHint{"search": {ReadOnly: ccBool(true), AlwaysLoad: ccBool(true)}},
		}, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "Search the docs."), map[string]any{
				"skillOverrides": map[string]any{"update-config": "off", "fewer-permission-prompts": "off", "init": "off"},
				"toolHints":      map[string]any{"search": map[string]any{"readOnly": true, "alwaysLoad": true}},
			})
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > omits skill overrides when they are not configured
		{name: "omits skill overrides when they are not configured", run: func(t *testing.T, sc *ccScenario) {
			if _, ok := sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "inspect the project")["skillOverrides"]; ok {
				t.Fatal("start frame has skillOverrides")
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > defaults to summarized adaptive thinking
		{name: "defaults to summarized adaptive thinking", run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "think about this"), map[string]any{"thinking": map[string]any{"type": "adaptive", "display": "summarized"}})
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends environment configuration to the bridge
		{name: "sends environment configuration to the bridge", settings: claudecode.Settings{Env: map[string]string{"DEPLOYMENT_ENV": "staging"}}, run: func(t *testing.T, sc *ccScenario) {
			ccMatchObject(t, sc.startPrompt(harness.StartOptions{}, harness.TurnSettings{}, "inspect the project"), map[string]any{"env": map[string]any{"DEPLOYMENT_ENV": "staging"}})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCCScenario(t, c)) })
	}
}

// TS it.each([true, false, undefined]): the Go analogue of undefined is a nil
// *bool.
func TestTSCCAutoModeToBridge(t *testing.T) {
	for _, tc := range []struct {
		label string
		auto  *bool
	}{{"true", ccBool(true)}, {"false", ccBool(false)}, {"undefined", nil}} {
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > sends autoMode=%s to the bridge
		t.Run("sends autoMode="+tc.label+" to the bridge", func(t *testing.T) {
			sc := newCCScenario(t, ccCase{settings: claudecode.Settings{AutoMode: tc.auto}})
			start := sc.startPrompt(harness.StartOptions{PermissionMode: "allow-reads"}, harness.TurnSettings{}, "Inspect the project.")
			ccMatchObject(t, start, map[string]any{"permissionMode": "allow-reads"})
			if tc.auto == nil {
				if _, ok := start["autoMode"]; ok {
					t.Fatalf("start frame has autoMode: %v", start["autoMode"])
				}
			} else {
				ccMatchObject(t, start, map[string]any{"autoMode": *tc.auto})
			}
		})
	}
	_ = strings.TrimSpace
}
