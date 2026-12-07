package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116revpolicyPanicRenderer struct{ *runnerMockRenderer }

func (r116revpolicyPanicRenderer) ReadToolApproval(context.Context, AgentTUIToolApprovalRequest, TerminalSessionOptions) (AgentTUIToolApprovalResponse, error) {
	panic("r116 approval input boom")
}

// End to end through Run: a renderer whose approval reader panics ends the run
// with an error, and the agent is never continued with an approval.
func TestR116revpolicyRunApprovalReaderPanicEndsRunUnapproved(t *testing.T) {
	mock := &runnerMockAgent{}
	base := &runnerMockRenderer{
		prompts: []string{"run"},
		renderedMessages: [][]types.Message{{{
			Role: types.RoleAssistant,
			Content: []types.ContentPart{types.ToolApprovalRequestContent{
				ApprovalID: "approval-1",
				ToolCall:   types.ToolCall{ID: "call-1", ToolName: "shell", Arguments: map[string]interface{}{"command": "date"}},
			}},
		}}},
	}
	runner := NewAgentTUIRunner(AgentTUIRunnerOptions{Agent: mock, Renderer: r116revpolicyPanicRenderer{base}})
	err := runner.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "r116 approval input boom") {
		t.Fatalf("Run err = %v, want the panic as an error", err)
	}
	if len(mock.streamCalls) != 1 {
		t.Fatalf("stream calls = %d: the agent was continued after the approval reader panicked", len(mock.streamCalls))
	}
}
