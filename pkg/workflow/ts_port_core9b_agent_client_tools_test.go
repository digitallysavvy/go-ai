package workflow

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// workflow-agent.test.ts "client-side tools (tools without execute)". TS
// mocks modelCallIterator; Go runs the loop over a scripted model whose
// responses are the iterator's tool-call steps. TS `next` called once is the
// model called once; result.messages (the iterator's messages) is the
// conversation the result reports.

func tsp9bToolStep(calls ...types.ToolCallContent) types.GenerateResult {
	var content []types.ContentPart
	for _, c := range calls {
		content = append(content, c)
	}
	return types.GenerateResult{Content: content, FinishReason: types.FinishReasonToolCalls}
}

func tsp9bObjectSchema(props map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": props}
}

var tsp9bTestPrompt = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}}}

// tsp9bConversationHasCall reports whether the result messages are the
// conversation up to the given tool call (user prompt first).
func tsp9bConversationHasCall(msgs []types.Message, id string) bool {
	if len(msgs) == 0 || msgs[0].Role != types.RoleUser {
		return false
	}
	for _, m := range msgs {
		for _, p := range m.Content {
			if c, ok := p.(types.ToolCallContent); ok && m.Role == types.RoleAssistant && c.ToolCallID == id {
				return true
			}
		}
	}
	return false
}

func tsp9bWrittenToolResult(w *tsp9bWritable, id, name string, input, output interface{}) bool {
	for _, p := range w.parts {
		if p.Type == provider.ChunkTypeToolResult && p.ToolResult != nil && p.ToolResult.ToolCallID == id && p.ToolResult.ToolName == name &&
			reflect.DeepEqual(p.ToolResult.Input, input) && reflect.DeepEqual(p.ToolResult.Result, output) {
			return true
		}
	}
	return false
}

func tsp9bWroteStartStep(w *tsp9bWritable) bool {
	for _, p := range w.parts {
		if p.Type == provider.ChunkTypeStartStep {
			return true
		}
	}
	return false
}

func TestTSPortCore9b_WorkflowAgentClientSideTools(t *testing.T) {
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > client-side tools (tools without execute) > should stop the loop and return unresolved toolCalls for tools without execute
	t.Run("stops with unresolved client tool call", func(t *testing.T) {
		m := &wfScriptModel{responses: []types.GenerateResult{tsp9bToolStep(types.ToolCallContent{ToolCallID: "ask-user-call-id", ToolName: "askUser", Input: `{"question":"What is your name?"}`})}}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{{Name: "askUser", Description: "Ask the user a question",
			Parameters: tsp9bObjectSchema(map[string]interface{}{"question": map[string]interface{}{"type": "string"}})}}})
		if err != nil {
			t.Fatal(err)
		}
		r := tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}})
		if len(m.opts) != 1 {
			t.Fatalf("model calls = %d, want 1", len(m.opts))
		}
		calls := r.ToolCalls()
		if len(calls) != 1 || calls[0].ID != "ask-user-call-id" || calls[0].ToolName != "askUser" || !reflect.DeepEqual(calls[0].Arguments, map[string]interface{}{"question": "What is your name?"}) {
			t.Fatalf("tool calls = %+v", calls)
		}
		if len(r.ToolResults()) != 0 {
			t.Fatalf("tool results = %+v", r.ToolResults())
		}
		if !tsp9bConversationHasCall(r.Messages(), "ask-user-call-id") {
			t.Fatalf("messages = %+v, want the conversation up to the tool call", r.Messages())
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > client-side tools (tools without execute) > should handle mixed executable and client-side tools in the same step
	t.Run("mixed executable and client tools", func(t *testing.T) {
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
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > client-side tools (tools without execute) > should stream executable tool results when a sibling needs approval
	t.Run("executable results stream beside approval", func(t *testing.T) {
		server := map[string]interface{}{"data": "from-server"}
		var c, approval tsp9bCounter
		m := &wfScriptModel{responses: []types.GenerateResult{tsp9bToolStep(
			types.ToolCallContent{ToolCallID: "server-call-id", ToolName: "serverTool", Input: `{}`},
			types.ToolCallContent{ToolCallID: "approval-call-id", ToolName: "approvalTool", Input: `{}`})}}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{
			{Name: "serverTool", Parameters: tsp9bObjectSchema(map[string]interface{}{}), Execute: c.exec(server)},
			{Name: "approvalTool", Parameters: tsp9bObjectSchema(map[string]interface{}{}), ToolApproval: true, Execute: approval.exec(nil)},
		}})
		if err != nil {
			t.Fatal(err)
		}
		w := &tsp9bWritable{}
		r := tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: w})
		if c.n() != 1 || approval.n() != 0 {
			t.Fatalf("server executed %d, approval tool executed %d", c.n(), approval.n())
		}
		found := false
		for _, res := range r.ToolResults() {
			found = found || res.ToolCallID == "server-call-id" && res.ToolName == "serverTool" && reflect.DeepEqual(res.Input, map[string]interface{}{}) && reflect.DeepEqual(res.Result, server)
		}
		if !found || !tsp9bWrittenToolResult(w, "server-call-id", "serverTool", map[string]interface{}{}, server) || tsp9bWroteStartStep(w) {
			t.Fatalf("results %+v / writable %+v", r.ToolResults(), w.parts)
		}
		wrote := false
		for _, p := range w.parts {
			if ui, ok := ToUIMessageChunk(p); ok && reflect.DeepEqual(map[string]interface{}(ui), map[string]interface{}{"type": "tool-approval-request", "approvalId": "approval-approval-call-id", "toolCallId": "approval-call-id"}) {
				wrote = true
			}
		}
		if !wrote {
			t.Fatalf("no tool-approval-request in the writable: %+v", w.parts)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > client-side tools (tools without execute) > should sign approval requests without writing the secret to the durable stream
	t.Run("signed request without the secret", func(t *testing.T) {
		const secret = "workflow-tool-approval-secret"
		m := &wfScriptModel{responses: []types.GenerateResult{tsp9bToolStep(types.ToolCallContent{ToolCallID: "approval-call-id", ToolName: "approvalTool", Input: `{"value":"test"}`})}}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, ExperimentalToolApprovalSecret: []byte(secret), Tools: []types.Tool{
			{Name: "approvalTool", Parameters: tsp9bValueSchema("string"), ToolApproval: true, Execute: (&tsp9bCounter{}).exec(nil)},
		}})
		if err != nil {
			t.Fatal(err)
		}
		w := &tsp9bWritable{}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: w})
		var request ai.UIMessageChunk
		for _, p := range w.parts {
			if ui, ok := ToUIMessageChunk(p); ok && ui["type"] == "tool-approval-request" && request == nil {
				request = ui
			}
		}
		sig, _ := request["signature"].(string)
		if len(request) != 4 || request["approvalId"] != "approval-approval-call-id" || request["toolCallId"] != "approval-call-id" || sig == "" {
			t.Fatalf("approval request = %v", request)
		}
		raw, err := json.Marshal(w.parts)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) {
			t.Fatal("the secret was written to the durable stream")
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > client-side tools (tools without execute) > should call onFinish when stopping for client-side tools
	t.Run("onFinish when stopping for client tools", func(t *testing.T) {
		m := &wfScriptModel{responses: []types.GenerateResult{tsp9bToolStep(types.ToolCallContent{ToolCallID: "ask-id", ToolName: "askUser", Input: `{"question":"confirm?"}`})}}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{{Name: "askUser", Parameters: tsp9bObjectSchema(map[string]interface{}{"question": map[string]interface{}{"type": "string"}})}}})
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var events []ai.OnFinishEvent
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{},
			OnFinish: func(_ context.Context, e ai.OnFinishEvent) {
				mu.Lock()
				events = append(events, e)
				mu.Unlock()
			}})
		mu.Lock()
		defer mu.Unlock()
		if len(events) != 1 || events[0].Steps == nil || events[0].Messages == nil {
			t.Fatalf("onFinish events = %+v", events)
		}
	})
}
