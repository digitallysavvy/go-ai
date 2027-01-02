package workflow

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Go accepts conversation history rather than a standalone model prompt.
// Pin both the orphan response rejection and the corresponding valid history.
func TestTSPortWfRestProviderApproval(t *testing.T) {
	prompt := []types.Message{
		wf3SystemMsg("You are helpful."),
		{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{MediaType: "image/png", URL: "https://example.com/a.png"}}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true},
			types.ToolResultContent{ToolCallID: "call-1", ToolName: "weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "sunny"}},
		}},
	}
	_, _, err := processWorkflowApprovalResume(context.Background(), workflowApprovalResumeOptions{messages: prompt})
	var invalid *ai.InvalidToolApprovalError
	if !errors.As(err, &invalid) || invalid.ApprovalID != "approval-1" {
		t.Fatalf("orphan response error=%v", err)
	}
	assistant := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ToolCallContent{ToolCallID: "provider-call", ToolName: "weather", ProviderExecuted: true, Input: "{}"},
		types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "provider-call"},
	}}
	history := []types.Message{prompt[0], prompt[1], assistant, prompt[2]}
	want := ai.CloneModelMessages(history)
	want[3].Content[0] = types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true, ProviderExecuted: true}
	got, parts, err := processWorkflowApprovalResume(context.Background(), workflowApprovalResumeOptions{messages: history})
	if err != nil || len(parts) != 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("messages=%+v, parts=%v, error=%v", got, parts, err)
	}
}
