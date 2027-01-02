package codex

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/stretchr/testify/require"
)

// TS key: bc7a57652800
// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: inboundMessageSchema > accepts a start message
func TestTSPortCodexNaportCodexProtocolStart(t *testing.T) {
	webSearch := true
	session := &session{opts: sessionOptions{
		reasoningEffort: "high",
		webSearch:       &webSearch,
		codexConfig:     map[string]any{"model_verbosity": "low", "features": map[string]any{"multi_agent": false}},
	}}
	frame := session.buildStartFrame(harnessutil.PromptContent{Text: "hi"}, harness.TurnSettings{
		Instructions: "Be concise.", Model: "gpt-5.1", Tools: []harness.ToolSpec{{Name: "deploy"}},
	}, nil, true, false)
	wire, err := bridge.MarshalInbound(frame)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":"hi","instructions":"Be concise.","restartThread":true,"tools":[{"name":"deploy"}],"model":"gpt-5.1","reasoningEffort":"high","webSearch":true,"codexConfig":{"model_verbosity":"low","features":{"multi_agent":false}}}`, string(wire))
}

// TS key: 999744a8720e
// TS: packages/harness-codex/src/codex-bridge-protocol.test.ts :: inboundMessageSchema > accepts %s reasoning effort in a start message
func TestTSPortCodexNaportCodexProtocolEffort(t *testing.T) {
	for _, effort := range []string{"xhigh", "max"} {
		t.Run(effort, func(t *testing.T) {
			wire, err := bridge.MarshalInbound(StartFrame{
				StartBase: bridge.StartBase{Prompt: "Solve a difficult problem."}, ReasoningEffort: effort,
			})
			require.NoError(t, err)
			require.JSONEq(t, `{"type":"start","prompt":"Solve a difficult problem.","tools":[],"reasoningEffort":"`+effort+`"}`, string(wire))
		})
	}
}

// TS key: 3e943816cfca
// TS: packages/harness-codex/src/bridge/index.test.ts :: Codex bridge config > passes %s reasoning effort to app-server
func TestTSPortCodexNaportCodexStartEffort(t *testing.T) {
	for _, effort := range []string{"xhigh", "max"} {
		t.Run(effort, func(t *testing.T) {
			session := &session{opts: sessionOptions{reasoningEffort: effort}}
			frame := session.buildStartFrame(harnessutil.PromptContent{Text: "Use the weather tool."}, harness.TurnSettings{}, nil, false, false)
			wire, err := bridge.MarshalInbound(frame)
			require.NoError(t, err)
			require.JSONEq(t, `{"type":"start","prompt":"Use the weather tool.","tools":[],"reasoningEffort":"`+effort+`"}`, string(wire))
		})
	}
}

// TS key: 5f19eb5219df
// TS: packages/harness-codex/src/bridge/index.test.ts :: Codex bridge config > passes the requested JSON schema to app-server
func TestTSPortCodexNaportCodexStartSchema(t *testing.T) {
	session := &session{}
	frame := session.buildStartFrame(harnessutil.PromptContent{Text: "Use the weather tool."}, harness.TurnSettings{}, &harness.ResponseFormat{
		Type: "json", Schema: map[string]any{
			"type": "object", "properties": map[string]any{"answer": map[string]any{"type": "string"}}, "required": []string{"answer"},
		},
	}, false, false)
	wire, err := bridge.MarshalInbound(frame)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":"Use the weather tool.","tools":[],"responseFormat":{"type":"json","schema":{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}}}`, string(wire))
}

// TS key: 0475f328dd0e
// TS: packages/harness-codex/src/bridge/index.test.ts :: Codex bridge config > resumes an app-server thread by id
func TestTSPortCodexNaportCodexStartResume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := &r100integConn{closed: make(chan struct{})}
		channel := bridge.NewChannel(bridge.ChannelOptions{Connect: func(context.Context) (bridge.Conn, error) { return conn, nil }})
		require.NoError(t, channel.Open(t.Context(), false))
		t.Cleanup(channel.Close)
		session := newSession(sessionOptions{
			sessionID: "test-session", channel: channel,
			sandbox: bridgetest.NewSandbox(), sandboxHomeDir: "/home/agent",
			isResume: true, seedResumeThreadOnFirstPrompt: true, resumeThreadID: "thread-previous",
		})
		_, err := session.DoPromptTurn(t.Context(), harness.PromptTurnOptions{
			Prompt: harness.TextPrompt("Use the weather tool."),
			Emit:   func(harness.StreamPart) {},
		})
		require.NoError(t, err)
		synctest.Wait()
		conn.mu.Lock()
		defer conn.mu.Unlock()
		require.Len(t, conn.sent, 1)
		require.JSONEq(t, `{"type":"start","prompt":"Use the weather tool.","tools":[],"resumeThreadId":"thread-previous"}`, string(conn.sent[0]))
	})
}
