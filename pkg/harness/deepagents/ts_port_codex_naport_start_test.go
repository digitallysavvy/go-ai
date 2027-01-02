package deepagents

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/stretchr/testify/require"
)

// TS key: d665ab43ee8a
// TS: packages/harness-deepagents/src/deepagents-bridge-protocol.test.ts :: deepagents bridge protocol > parses a start message with deepagents extensions
func TestTSPortCodexNaportDeepAgentsStart(t *testing.T) {
	wire, err := bridge.MarshalInbound(StartMessage{
		StartBase: bridge.StartBase{
			Prompt: "hello", Model: "anthropic/claude-sonnet-4",
			Tools: []harness.ToolSpec{{Name: "lookup", Description: "d", InputSchema: map[string]any{}}},
		},
		Instructions: "be terse",
		Thinking:     &ThinkingConfig{Type: ThinkingTypeAdaptive, Display: "summarized"},
		Effort:       "max",
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":"hello","model":"anthropic/claude-sonnet-4","tools":[{"name":"lookup","description":"d","inputSchema":{}}],"instructions":"be terse","thinking":{"type":"adaptive","display":"summarized"},"effort":"max"}`, string(wire))
}

// TS key: 2eae08522c30
// TS: packages/harness-deepagents/src/deepagents-bridge-protocol.test.ts :: deepagents bridge protocol > parses mixed text and image prompt content
func TestTSPortCodexNaportDeepAgentsMixedPrompt(t *testing.T) {
	wire, err := bridge.MarshalInbound(StartMessage{
		PromptContent: &harnessutil.PromptContent{Parts: []harnessutil.PromptContentPart{
			{Type: "text", Text: "Describe this image."},
			{Type: "image", Data: "AQID", MediaType: "image/png"},
		}},
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":[{"type":"text","text":"Describe this image."},{"type":"image","data":"AQID","mediaType":"image/png"}],"tools":[]}`, string(wire))
}

// TS key: 27301d7cde38
// TS: packages/harness-deepagents/src/deepagents-bridge-protocol.test.ts :: deepagents bridge protocol > parses forced extended thinking configuration
func TestTSPortCodexNaportDeepAgentsForcedThinking(t *testing.T) {
	wire, err := bridge.MarshalInbound(StartMessage{
		StartBase: bridge.StartBase{Prompt: "hello", Tools: []harness.ToolSpec{}},
		Thinking:  &ThinkingConfig{Type: ThinkingTypeEnabled, BudgetTokens: 4096, Display: "summarized"},
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","prompt":"hello","tools":[],"thinking":{"type":"enabled","budget_tokens":4096,"display":"summarized"}}`, string(wire))
}
