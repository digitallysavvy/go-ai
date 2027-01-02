package workflow

import (
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Fixed by core-13 (ruling 42): was red: an approved tool that resumes runs through tool.Execute
// directly (pkg/workflow/workflow_agent.go:1632), so the integrations'
// ExecuteTool wrapper is never called; a tool call in the same run that is
// not a resume does call it (pkg/ai/generate.go:3226). TS wraps both.

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > tool approval > stream > should emit telemetry when an approved tool resumes
func TestTSPortWf3CompatApprovedToolResumeEmitsTelemetry(t *testing.T) {
	rec := &wf3Tel{wrap: true}
	tl := wf3EchoTool()
	tl.NeedsApproval = true
	msgs := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "testTool", Arguments: map[string]interface{}{"value": "test"}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-call-1", ToolCallID: "call-1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: true}}},
	}
	wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf3Simple()), Tools: []types.Tool{tl}, Telemetry: wf3TelOpts(rec)}, WorkflowStreamOptions{Messages: msgs})
	var got []string
	for _, n := range rec.names() {
		if strings.HasPrefix(n, "onToolExecution") || n == "executeTool" {
			got = append(got, n)
		}
	}
	if want := []string{"onToolExecutionStart", "executeTool", "onToolExecutionEnd:success"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tool events = %v, want %v", got, want)
	}
}
