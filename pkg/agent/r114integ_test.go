package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 114 integrator (coordinator ruling): a ToolApprover that panics
// denies the call with a reason naming the panic; the run goes on and the
// tool does not execute.
func TestR114integToolApproverPanicDenies(t *testing.T) {
	tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			t.Error("denied tool executed")
			return nil, nil
		}}
	model := &mockLanguageModel{responses: []types.GenerateResult{
		{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls},
		{Text: "ok", FinishReason: types.FinishReasonStop},
	}}
	res, err := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{tool}, MaxSteps: 3,
		ToolApprovalRequired: true, ToolApprover: func(types.ToolCall) bool { panic("r114 boom") }}).GenerateAgent(context.Background(), AgentGenerateOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, part := range res.Steps[0].Content {
		if r, ok := part.(types.ToolApprovalResponseContent); ok {
			found = true
			if r.Approved || !strings.Contains(r.Reason, "ToolApprover panicked: r114 boom") {
				t.Fatalf("approval response = %+v, want a denial naming the panic", r)
			}
		}
	}
	if !found {
		t.Fatalf("no approval response in %+v", res.Steps[0].Content)
	}
}
