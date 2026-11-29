package agent

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// The legacy loop's root end event starts its responseMessages with the
// approval resume's response messages (TS initialResponseMessages), then the
// steps' messages.
func TestR101integLoopEndEventResponseMessagesStartWithResume(t *testing.T) {
	executed := 0
	tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed++
		return "approved result", nil
	}}
	history := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: "{}"},
			types.ToolApprovalRequestContent{ApprovalID: "a1", ToolCallID: "c1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "a1", Approved: true},
		}},
	}
	model := &mockLanguageModel{responses: []types.GenerateResult{{
		Text: "done", Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop,
	}}}
	integ := &r101tel2Integration{}
	a := NewToolLoopAgent(AgentConfig{
		Model: model, Tools: []types.Tool{tool},
		ToolApproval: map[string]interface{}{"t": types.ToolApprovalStatusUserApproval},
		OnWarning:    func(ai.LogWarningsOptions) {},
		Telemetry:    &ai.TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integ}},
	})
	if _, err := a.GenerateAgent(context.Background(), AgentGenerateOptions{Messages: history}); err != nil {
		t.Fatal(err)
	}
	if executed != 1 {
		t.Fatalf("tool executed %d times, want 1 (approval resume)", executed)
	}
	integ.mu.Lock()
	defer integ.mu.Unlock()
	if len(integ.ends) != 1 {
		t.Fatalf("%d end events", len(integ.ends))
	}
	msgs := integ.ends[0].ResponseMessages
	if len(msgs) < 2 {
		t.Fatalf("response messages = %+v, want the resume's tool message then the step's", msgs)
	}
	first := msgs[0]
	if first.Role != types.RoleTool {
		t.Fatalf("first response message role = %s, want tool (resume): %+v", first.Role, msgs)
	}
	found := false
	for _, p := range first.Content {
		if tr, ok := p.(types.ToolResultContent); ok && tr.ToolCallID == "c1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("first response message has no c1 tool result: %+v", first)
	}
}
