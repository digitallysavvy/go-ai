//go:build tsportred

package workflow

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Finding M3: WorkflowStreamResult.ToolCalls/ToolResults (the embedded
// StreamTextResult accessors) aggregate every step; TS result.toolCalls and
// toolResults are the last step's, so a run ending with a text step reports
// none.
//
// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > client-side tools (tools without execute) > should have empty toolCalls when all tools complete normally
func TestTSPortCore9b_WorkflowAgentEmptyToolCallsAfterCompletion(t *testing.T) {
	m := &wfScriptModel{responses: []types.GenerateResult{
		tsp9bToolStep(types.ToolCallContent{ToolCallID: "server-call-id", ToolName: "serverTool", Input: `{}`}),
		{Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop},
	}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{{Name: "serverTool", Parameters: tsp9bObjectSchema(map[string]interface{}{}), Execute: (&tsp9bCounter{}).exec("result")}}})
	if err != nil {
		t.Fatal(err)
	}
	r := tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}})
	if len(r.ToolCalls()) != 0 || len(r.ToolResults()) != 0 {
		t.Fatalf("tool calls %+v, results %+v", r.ToolCalls(), r.ToolResults())
	}
}
