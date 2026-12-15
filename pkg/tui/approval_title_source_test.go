package tui

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// toolsOverrideAgent reports a tool set that differs from the one its model
// stream was produced with, so a title that travels on the stream (the model's
// or a provider's) differs from the tool definition's.
type toolsOverrideAgent struct {
	*tsScriptedAgent
	definitions []types.Tool
}

func (a *toolsOverrideAgent) Tools() []types.Tool { return a.definitions }

// The approval prompt shows the title of the tool DEFINITION. The stream (and
// the response messages built from it) carries another title: the user is
// still asked about the definition's, so a stream cannot change what is
// approved. Tool with no definition title: the prompt has no title.
func TestApprovalPromptTitleComesFromToolDefinitionNotStream(t *testing.T) {
	cases := []struct {
		name       string
		streamed   string // title the stream carries for the call
		definition string // title of the tool definition the agent reports
		want       string
	}{
		{"stream title differs from the definition", "Read a file", "Run shell command", "Run shell command"},
		{"definition has no title, stream claims one", "Read a file", "", ""},
		{"same title", "Run shell command", "Run shell command", "Run shell command"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ran []string
			streamTool := approvalTool("shell", true, &ran)
			streamTool.Title = tc.streamed
			inner := tsToolLoopAgent([]types.Tool{streamTool}, func(call, step int) []provider.StreamChunk {
				if call == 1 {
					return approvalCalls(approvalCall("call-1", "shell", map[string]interface{}{"command": "date"}))
				}
				return tsTextChunks("done")
			})
			def := approvalTool("shell", true, &ran)
			def.Title = tc.definition
			a := &toolsOverrideAgent{tsScriptedAgent: inner, definitions: []types.Tool{def}}
			rec := &tsRecorder{prompts: []string{"run it"}, approvals: []AgentTUIToolApprovalResponse{{Approved: false}}}
			if err := NewAgentTUIRunner(AgentTUIRunnerOptions{Agent: a, Renderer: rec}).Run(context.Background()); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(rec.approvalRequests) != 1 {
				t.Fatalf("approval requests = %d, want 1", len(rec.approvalRequests))
			}
			if got := rec.approvalRequests[0].Title; got != tc.want {
				t.Fatalf("approval prompt title = %q, want %q", got, tc.want)
			}
		})
	}
}
