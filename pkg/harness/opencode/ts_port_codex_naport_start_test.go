package opencode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/stretchr/testify/require"
)

// TS key: 1ba61ecdd748
// TS: packages/harness-opencode/src/opencode-bridge-protocol.test.ts :: OpenCode bridge protocol > accepts prompt and compact start operations
func TestTSPortCodexNaportOpenCodeStartOperations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start StartMessage
		want  string
	}{
		{
			name: "prompt",
			start: StartMessage{
				StartBase: bridge.StartBase{Prompt: "hi", Tools: []harness.ToolSpec{}},
				Operation: OperationPrompt, Variant: "high",
			},
			want: `{"type":"start","operation":"prompt","prompt":"hi","tools":[],"variant":"high"}`,
		},
		{
			name:  "compact",
			start: StartMessage{Operation: OperationCompact, ResumeSessionID: "ses_123"},
			want:  `{"type":"start","operation":"compact","prompt":"","tools":[],"resumeSessionId":"ses_123"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := bridge.MarshalInbound(tc.start)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(wire))
		})
	}
}

// TS key: 702bbcb119cd
// TS: packages/harness-opencode/src/opencode-bridge-protocol.test.ts :: OpenCode bridge protocol > accepts text and image prompt content
func TestTSPortCodexNaportOpenCodeMixedPrompt(t *testing.T) {
	wire, err := bridge.MarshalInbound(StartMessage{
		Operation: OperationPrompt,
		PromptContent: &harnessutil.PromptContent{Parts: []harnessutil.PromptContentPart{
			{Type: "text", Text: "What is in this image?"},
			{Type: "image", MediaType: "image/png", Data: "iVBORw0KGgo="},
		}},
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"start","operation":"prompt","tools":[],"prompt":[{"type":"text","text":"What is in this image?"},{"type":"image","mediaType":"image/png","data":"iVBORw0KGgo="}]}`, string(wire))
}
