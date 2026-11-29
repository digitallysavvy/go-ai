package agent

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS shouldStartNextStep: an interrupted step, or client tool calls on a step
// that did not finish with stop or tool-calls, are the model's stop even when
// the step holds an approval request (getPendingToolCallStoppedBy).
func TestR100genAgentLoopStoppedByFollowsFinishReason(t *testing.T) {
	approval := types.ToolApprovalRequestContent{ApprovalID: "a1", ToolCallID: "c1"}
	call := types.ToolCall{ID: "c1", ToolName: "tool"}
	providerCall := types.ToolCall{ID: "c2", ToolName: "ptool", ProviderExecuted: true}
	for _, tc := range []struct {
		name string
		step types.StepResult
		want ai.StoppedBy
	}{
		{"approval", types.StepResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{approval}}, ai.StoppedByApproval},
		{"approval but length", types.StepResult{FinishReason: types.FinishReasonLength, ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{approval}}, ai.StoppedByModel},
		{"approval but interrupted", types.StepResult{FinishReason: types.FinishReasonInterrupted, ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{approval}}, ai.StoppedByModel},
		{"no client calls approval", types.StepResult{FinishReason: types.FinishReasonStop, ToolCalls: []types.ToolCall{providerCall}, Content: []types.ContentPart{approval}}, ai.StoppedByApproval},
		{"tool without execute", types.StepResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{call}}, ai.StoppedByToolWithoutExecute},
		{"tool without execute but length", types.StepResult{FinishReason: types.FinishReasonLength, ToolCalls: []types.ToolCall{call}}, ai.StoppedByModel},
		{"final answer", types.StepResult{FinishReason: types.FinishReasonStop}, ai.StoppedByModel},
	} {
		if got := agentLoopStoppedBy(tc.step); got != tc.want {
			t.Errorf("%s: stoppedBy = %q, want %q", tc.name, got, tc.want)
		}
	}
}
