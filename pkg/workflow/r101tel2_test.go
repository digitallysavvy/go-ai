package workflow

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS withFinalStepFields spreads the final step first and overrides none of
// warnings, stepNumber, rawFinishReason, request or response: the root end
// event carries the FINAL step's (not every step's), the static / dynamic
// splits collect every step, steps / finalStep are the step results, and the
// event has no stoppedBy or responseMessages.
func TestR101tel2RootEndEventCarriesFinalStepFields(t *testing.T) {
	w1 := types.Warning{Type: "unsupported", Setting: "seed"}
	w2 := types.Warning{Type: "unsupported", Setting: "topK"}
	steps := []types.StepResult{
		{StepNumber: 0, Warnings: []types.Warning{w1}, RawFinishReason: "tool_use", ReasoningText: "one",
			StaticToolCalls: []types.ToolCall{{ID: "a"}}, StaticToolResults: []types.ToolResult{{ToolCallID: "a"}},
			Response: types.StepResponse{ID: "r0", Messages: []types.Message{{}}}},
		{StepNumber: 1, Warnings: []types.Warning{w2}, RawFinishReason: "end_turn", ReasoningText: "two",
			DynamicToolCalls: []types.ToolCall{{ID: "b"}}, DynamicToolResults: []types.ToolResult{{ToolCallID: "b"}},
			Request:  types.StepRequest{URL: "https://example.com"},
			Response: types.StepResponse{ID: "r1"}},
	}
	e := workflowRootEndEvent("c", nil, nil, "p", "m", types.FinishReasonStop, "t", steps, types.Usage{})
	if want := []types.Warning{w2}; !reflect.DeepEqual(e.Warnings, want) {
		t.Errorf("warnings = %+v, want only the final step's %+v", e.Warnings, want)
	}
	if e.StepNumber != 1 || e.RawFinishReason != "end_turn" || e.ReasoningText != "two" || e.Request.URL != "https://example.com" || e.FinalResponse.ID != "r1" {
		t.Errorf("final step fields: %+v", e)
	}
	if len(e.StaticToolCalls) != 1 || len(e.DynamicToolCalls) != 1 || len(e.StaticToolResults) != 1 || len(e.DynamicToolResults) != 1 {
		t.Errorf("splits must span every step: %d %d %d %d", len(e.StaticToolCalls), len(e.DynamicToolCalls), len(e.StaticToolResults), len(e.DynamicToolResults))
	}
	if len(e.Steps) != 2 || e.FinalStep == nil || e.FinalStep.StepNumber != 1 {
		t.Errorf("steps = %d, finalStep = %+v", len(e.Steps), e.FinalStep)
	}
	if e.StoppedBy != "" || e.ResponseMessages != nil {
		t.Errorf("the workflow end event has no stoppedBy / responseMessages: %q %v", e.StoppedBy, e.ResponseMessages)
	}
}
