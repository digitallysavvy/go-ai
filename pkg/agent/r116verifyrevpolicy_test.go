package agent

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// ToolApprovalRequired with no ToolApprover must not run the tool: the guard
// cannot be switched off by leaving the approver out.
func TestR116verifyrevpolicyApprovalRequiredWithoutApproverDenies(t *testing.T) {
	ran := false
	tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			ran = true
			return nil, nil
		}}
	model := &mockLanguageModel{responses: []types.GenerateResult{
		{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls},
		{Text: "ok", FinishReason: types.FinishReasonStop},
	}}
	_, err := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{tool}, MaxSteps: 3, ToolApprovalRequired: true}).
		GenerateAgent(context.Background(), AgentGenerateOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if ran {
		t.Fatal("tool ran although approval is required and no approver is set")
	}
}

// A nil map passed as a per-call ToolApproval must not replace the agent's own
// approval configuration with an empty one.
func TestR116verifyrevpolicyNilMapOverrideKeepsAgentApproval(t *testing.T) {
	deny := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	})
	for name, override := range map[string]types.ToolApprovalConfig{
		"nil":                nil,
		"nil map any":        map[string]interface{}(nil),
		"nil map typed":      map[string]types.ToolApprovalValue(nil),
		"nil map other kind": map[string]types.GenericToolApprovalFunc(nil),
	} {
		c := AgentConfig{ToolApproval: deny}.withGenerateOptions(AgentGenerateOptions{ToolApproval: override})
		if _, ok := c.ToolApproval.(types.GenericToolApprovalFunc); !ok {
			t.Errorf("%s: agent approval replaced by %T", name, c.ToolApproval)
		}
	}
}
