//go:build tsportred

package workflow

import (
	"context"
	"reflect"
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

// Finding L4: after a step that pauses for a client-side tool, the Writable
// gets a finish-step/start-step boundary; TS writes the boundaries only when
// the loop continues (workflow-agent.ts paused path). The fix needs a
// client-call classification in workflowStreamWriter, a site
// TestR128ClientDispatchInventory has to register first.
//
// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > client-side tools (tools without execute) > should handle mixed executable and client-side tools in the same step
func TestTSPortCore9b_WorkflowAgentMixedClientTools(t *testing.T) {
	local := map[string]interface{}{"data": "from-server"}
	var c tsp9bCounter
	m := &wfScriptModel{responses: []types.GenerateResult{tsp9bToolStep(
		types.ToolCallContent{ToolCallID: "server-call-id", ToolName: "serverTool", Input: `{}`},
		types.ToolCallContent{ToolCallID: "client-call-id", ToolName: "clientTool", Input: `{"prompt":"confirm action"}`})}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{
		{Name: "serverTool", Description: "A server-side tool", Parameters: tsp9bObjectSchema(map[string]interface{}{}), Execute: c.exec(local)},
		{Name: "clientTool", Description: "A client-side tool", Parameters: tsp9bObjectSchema(map[string]interface{}{"prompt": map[string]interface{}{"type": "string"}})},
	}})
	if err != nil {
		t.Fatal(err)
	}
	w := &tsp9bWritable{}
	r := tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: w})
	if c.n() != 1 || len(m.opts) != 1 {
		t.Fatalf("server executed %d, model calls %d", c.n(), len(m.opts))
	}
	calls := r.ToolCalls()
	if len(calls) != 2 || calls[0].ID != "server-call-id" || calls[0].ToolName != "serverTool" || calls[1].ID != "client-call-id" || calls[1].ToolName != "clientTool" ||
		!reflect.DeepEqual(calls[1].Arguments, map[string]interface{}{"prompt": "confirm action"}) {
		t.Fatalf("tool calls = %+v", calls)
	}
	results := r.ToolResults()
	if len(results) != 1 || results[0].ToolCallID != "server-call-id" || results[0].ToolName != "serverTool" || !reflect.DeepEqual(results[0].Result, local) {
		t.Fatalf("tool results = %+v", results)
	}
	if !tsp9bWrittenToolResult(w, "server-call-id", "serverTool", map[string]interface{}{}, local) || tsp9bWroteStartStep(w) {
		t.Fatalf("writable parts = %+v", w.parts)
	}
	var unresolved []string
	for _, call := range calls {
		resolved := false
		for _, res := range results {
			resolved = resolved || res.ToolCallID == call.ID
		}
		if !resolved {
			unresolved = append(unresolved, call.ToolName)
		}
	}
	if !reflect.DeepEqual(unresolved, []string{"clientTool"}) {
		t.Fatalf("unresolved = %v", unresolved)
	}
	if !tsp9bConversationHasCall(r.Messages(), "client-call-id") {
		t.Fatalf("messages = %+v", r.Messages())
	}
}
