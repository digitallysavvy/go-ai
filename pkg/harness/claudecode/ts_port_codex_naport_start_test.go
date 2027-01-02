package claudecode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/stretchr/testify/require"
)

func naportClaudeStart(t *testing.T, settings Settings, prompt harnessutil.PromptContent, turn harness.TurnSettings, want string) {
	t.Helper()
	session := newSession(sessionOptions{
		startSettings:          startSettingsFrom(settings),
		thinking:               *settings.Thinking,
		maxTurns:               settings.MaxTurns,
		agentProgressSummaries: settings.AgentProgressSummaries,
		forwardSubagentText:    settings.ForwardSubagentText,
		env:                    settings.Env,
		permissionMode:         "allow-edits",
		builtinToolFiltering:   &harness.BuiltinToolFiltering{Mode: "deny", ToolNames: []string{"bash"}},
	})
	frame := session.buildStartFrame(prompt, turn, nil)
	wire, err := bridge.MarshalInbound(frame)
	require.NoError(t, err)
	require.JSONEq(t, want, string(wire))
}

// TS key: 3d3fd2865553
// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > accepts a start message
func TestTSPortCodexNaportClaudeStart(t *testing.T) {
	naportClaudeStart(t, Settings{
		Thinking:               &ThinkingConfig{Type: "adaptive", Display: "summarized"},
		MaxTurns:               5,
		AgentProgressSummaries: true,
		ForwardSubagentText:    true,
		Env:                    map[string]string{"DEPLOYMENT_ENV": "staging"},
	}, harnessutil.PromptContent{Text: "hi"}, harness.TurnSettings{
		Instructions: "Be concise.",
		Tools:        []harness.ToolSpec{{Name: "deploy"}},
		Model:        "claude-sonnet-4-5",
		Skills:       []harness.Skill{{Name: "weather-forecast"}, {Name: "weather-codes"}},
	}, `{
		"type":"start","prompt":"hi","instructions":"Be concise.","tools":[{"name":"deploy"}],
		"model":"claude-sonnet-4-5","maxTurns":5,"agentProgressSummaries":true,"forwardSubagentText":true,
		"env":{"DEPLOYMENT_ENV":"staging"},"thinking":{"type":"adaptive","display":"summarized"},
		"skills":["weather-forecast","weather-codes"],"readableSkillRoots":["/.claude/skills/weather-forecast","/.claude/skills/weather-codes"],
		"permissionMode":"allow-edits","builtinToolFiltering":{"mode":"deny","toolNames":["bash"]}
	}`)
}

// TS key: 0087ee0aaa68
// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > accepts a start message with text and image prompt content
func TestTSPortCodexNaportClaudeMultimodalStart(t *testing.T) {
	frame := StartFrame{
		Thinking: &ThinkingConfig{Type: "disabled"},
		PromptContent: &harnessutil.PromptContent{Parts: []harnessutil.PromptContentPart{
			{Type: "text", Text: "What is in this image?"},
			{Type: "image", MediaType: "image/png", Data: "iVBORw0KGgo="},
		}},
	}
	wire, err := bridge.MarshalInbound(frame)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","tools":[],"thinking":{"type":"disabled"},"prompt":[{"type":"text","text":"What is in this image?"},{"type":"image","mediaType":"image/png","data":"iVBORw0KGgo="}]}`, string(wire))
}

// TS key: 4d17de097988
// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > keeps additional directories, strict MCP config, and the budget limit on a start message
func TestTSPortCodexNaportClaudeStartLimits(t *testing.T) {
	strict := true
	budget := 0.5
	session := newSession(sessionOptions{
		thinking:      ThinkingConfig{Type: "adaptive", Display: "summarized"},
		startSettings: startSettingsFrom(Settings{AdditionalDirectories: []string{"/vercel/sandbox/shared"}, StrictMCPConfig: &strict, MaxBudgetUSD: &budget}),
	})
	frame := session.buildStartFrame(harnessutil.PromptContent{Text: "hi"}, harness.TurnSettings{}, nil)
	wire, err := bridge.MarshalInbound(frame)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":"hi","tools":[],"thinking":{"type":"adaptive","display":"summarized"},"additionalDirectories":["/vercel/sandbox/shared"],"strictMcpConfig":true,"maxBudgetUsd":0.5}`, string(wire))
}

// TS key: 63cc5b1533c1
// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > keeps the question timeout and excludeDynamicSections on a start message
func TestTSPortCodexNaportClaudeQuestionTimeout(t *testing.T) {
	timeout := 600_000
	exclude := true
	session := newSession(sessionOptions{
		thinking:      ThinkingConfig{Type: "adaptive", Display: "summarized"},
		startSettings: startSettingsFrom(Settings{QuestionTimeoutMs: &timeout, ExcludeDynamicSections: &exclude}),
	})
	frame := session.buildStartFrame(harnessutil.PromptContent{Text: "hi"}, harness.TurnSettings{}, nil)
	wire, err := bridge.MarshalInbound(frame)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":"hi","tools":[],"thinking":{"type":"adaptive","display":"summarized"},"questionTimeoutMs":600000,"excludeDynamicSections":true}`, string(wire))
}

// TS key: 6173793af3c2
// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > preserves skill overrides
func TestTSPortCodexNaportClaudeSkillOverrides(t *testing.T) {
	session := newSession(sessionOptions{
		thinking: ThinkingConfig{Type: "disabled"},
		startSettings: startSettingsFrom(Settings{SkillOverrides: map[string]SkillOverride{
			"enabled-skill": "on", "name-only-skill": "name-only",
			"user-invocable-skill": "user-invocable-only", "disabled-skill": "off",
		}}),
	})
	frame := session.buildStartFrame(harnessutil.PromptContent{Text: "hi"}, harness.TurnSettings{}, nil)
	wire, err := bridge.MarshalInbound(frame)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":"hi","tools":[],"thinking":{"type":"disabled"},"skillOverrides":{"enabled-skill":"on","name-only-skill":"name-only","user-invocable-skill":"user-invocable-only","disabled-skill":"off"}}`, string(wire))
}

// TS key: 20b56e59d61e
// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > accepts autoMode=%s
func TestTSPortCodexNaportClaudeAutoMode(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		name  string
		value *bool
		wire  string
	}{
		{"true", &on, `{"type":"start","prompt":"hi","tools":[],"thinking":{"type":"disabled"},"autoMode":true}`},
		{"false", &off, `{"type":"start","prompt":"hi","tools":[],"thinking":{"type":"disabled"},"autoMode":false}`},
		{"omitted", nil, `{"type":"start","prompt":"hi","tools":[],"thinking":{"type":"disabled"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := newSession(sessionOptions{thinking: ThinkingConfig{Type: "disabled"}, startSettings: startSettingsFrom(Settings{AutoMode: tc.value})})
			wire, err := bridge.MarshalInbound(session.buildStartFrame(harnessutil.PromptContent{Text: "hi"}, harness.TurnSettings{}, nil))
			require.NoError(t, err)
			require.JSONEq(t, tc.wire, string(wire))
		})
	}
}

// TS key: 95bda85cdf93
// TS: packages/harness-claude-code/src/claude-code-bridge-protocol.test.ts :: inboundMessageSchema > accepts a start message naming the exact conversation to resume
func TestTSPortCodexNaportClaudeExactConversation(t *testing.T) {
	session := newSession(sessionOptions{thinking: ThinkingConfig{Type: "disabled"}, resumeSessionID: "claude-session-1", isResume: true})
	frame := session.buildStartFrame(harnessutil.PromptContent{Text: "hi"}, harness.TurnSettings{}, nil)
	session.mu.Lock()
	frame.Continue, frame.ResumeSessionID = session.resumeFields()
	session.mu.Unlock()
	wire, err := bridge.MarshalInbound(frame)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":"hi","tools":[],"thinking":{"type":"disabled"},"resumeSessionId":"claude-session-1"}`, string(wire))
}
