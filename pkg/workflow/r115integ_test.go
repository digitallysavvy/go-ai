package workflow

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR115integResumeUnnamedNeedsApprovalLiteralIsTruthy: a tool whose
// approval setting is an unnamed function literal (the natural way to write
// one; pkg/ai calls it like the named type) declares approval on resume, as
// the named ToolNeedsApprovalFunc does. Before, the type switch knew only the
// named types: the approved call was refused with "does not require
// approval".
func TestR115integResumeUnnamedNeedsApprovalLiteralIsTruthy(t *testing.T) {
	rows := []struct {
		name string
		set  func(*types.Tool)
	}{
		{"NeedsApproval literal", func(tool *types.Tool) {
			tool.NeedsApproval = func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { return false }
		}},
		{"ToolApproval literal", func(tool *types.Tool) {
			tool.ToolApproval = func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { return false }
		}},
		{"legacy NeedsApproval literal", func(tool *types.Tool) {
			tool.NeedsApproval = func(context.Context, map[string]interface{}) bool { return false }
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			model := &wfMockModel{}
			executions := 0
			tool := types.Tool{
				Name: "getWeather",
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executions++
					return "sunny", nil
				},
			}
			row.set(&tool)
			agent, err := NewWorkflowAgent(WorkflowAgent{Model: model, Tools: []types.Tool{tool}})
			if err != nil {
				t.Fatal(err)
			}
			stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: workflowApprovalMessages("")})
			if err != nil {
				t.Fatal(err)
			}
			_ = stream.Steps()
			tr := lastToolResultInPrompt(t, model, "weather-1")
			if executions != 1 || (tr.Output != nil && tr.Output.Type == types.ToolResultOutputErrorText) {
				t.Fatalf("executions=%d output=%+v, want the approved call to run", executions, tr.Output)
			}
		})
	}
}

// TestR115integLegacyApprovalLiteralGetsCallbackMessages: an unnamed legacy
// approval literal is wrapped like the named ToolApprovalFunc (it receives
// the tool callback messages, without the system prompt).
func TestR115integLegacyApprovalLiteralGetsCallbackMessages(t *testing.T) {
	var got []types.Message
	lit := func(_ types.ToolCall, _ []types.Tool, messages []types.Message, _ interface{}, _ map[string]interface{}) types.ToolApprovalResult {
		got = messages
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	}
	wrapped, ok := workflowApprovalValue(lit).(types.ToolApprovalFunc) //nolint:staticcheck // legacy function type under test
	if !ok {
		t.Fatalf("legacy literal not wrapped: %T", workflowApprovalValue(lit))
	}
	wrapped(types.ToolCall{ID: "c1"}, nil, []types.Message{{Role: types.RoleSystem}, {Role: types.RoleUser}}, nil, nil)
	if len(got) != 1 || got[0].Role != types.RoleUser {
		t.Fatalf("messages = %+v, want the user message only", got)
	}
}
