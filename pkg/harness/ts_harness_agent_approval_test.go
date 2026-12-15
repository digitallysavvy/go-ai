package harness

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the approval-continuation cases of TS harness-agent.test.ts.
// Go idiom: TS builds the continuation messages with convertToModelMessages
// from UI messages; Go builds the equivalent model messages directly (an
// assistant tool-call/approval-request message followed by the tool message
// carrying the approval responses).

func tsHAApprovalMessage(approvalID string, approved bool, reason string) types.Message {
	return types.Message{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolApprovalResponseContent{ApprovalID: approvalID, Approved: approved, Reason: reason},
	}}
}

// tsHACollectApprovalIDs drains the stream and returns the approval request ids.
func tsHACollectApprovalIDs(result *ai.StreamTextResult) []string {
	var ids []string
	for {
		c, err := result.FullStream().Next()
		if err != nil {
			return ids
		}
		if c.Type == provider.ChunkTypeToolApprovalRequest && c.ToolApprovalRequest != nil {
			ids = append(ids, c.ToolApprovalRequest.ApprovalID)
		}
	}
}

func tsHAWriteTool(calls *atomic.Int32) types.Tool {
	return types.Tool{Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			calls.Add(1)
			return map[string]interface{}{"value": in["value"]}, nil
		}}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > retains a host approval result across a subsequent approval pause and session resume
func TestTSHarnessAgentRetainsHostApprovalResultAcrossSubsequentApprovalPauseAndSessionResume(t *testing.T) {
	var firstExecute, secondExecute atomic.Int32
	var continuations atomic.Int32
	toolCalls := FinishReason{Unified: FinishReasonToolCalls, Raw: "host-input"}
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&ToolCallPart{ToolCallID: "host-1", ToolName: "first_write", Input: `{"value":"first"}`}, &FinishStepPart{FinishReason: toolCalls}}
		},
		continueScript: func(func(string, interface{})) []StreamPart {
			if continuations.Add(1) == 1 {
				return []StreamPart{&ToolCallPart{ToolCallID: "host-2", ToolName: "second_write", Input: `{"value":"second"}`}, &FinishStepPart{FinishReason: toolCalls}}
			}
			return tsHAFinishToolCalls()
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness,
		UserTools:    map[string]types.Tool{"first_write": tsHAWriteTool(&firstExecute), "second_write": tsHAWriteTool(&secondExecute)},
		ToolApproval: ToolApprovalConfiguration{"first_write": ai.ToolApprovalStatusUserApproval, "second_write": ai.ToolApprovalStatusUserApproval}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sb := testSandbox()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session, Prompt: "Write both values."}})
	if err != nil {
		t.Fatal(err)
	}
	firstIDs := tsHACollectApprovalIDs(first)
	if len(firstIDs) != 1 {
		t.Fatalf("first approval ids = %v", firstIDs)
	}
	continued, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session,
		Messages: append(first.ResponseMessages(), tsHAApprovalMessage(firstIDs[0], true, ""))}})
	if err != nil {
		t.Fatal(err)
	}
	secondIDs := tsHACollectApprovalIDs(continued)
	if len(secondIDs) != 1 {
		t.Fatalf("second approval ids = %v", secondIDs)
	}
	if firstExecute.Load() != 1 || secondExecute.Load() != 0 {
		t.Fatalf("execute first=%d second=%d, want 1/0", firstExecute.Load(), secondExecute.Load())
	}
	if len(mock.toolResults) != 1 || mock.toolResults[0].ToolCallID != "host-1" || !reflect.DeepEqual(mock.toolResults[0].Output, map[string]interface{}{"value": "first"}) {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
	resumeFrom, err := session.Detach(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cf := resumeFrom.ContinueFrom
	if cf == nil || len(cf.PendingToolApprovals) != 1 || cf.PendingToolApprovals[0].ToolCallID != "host-2" || cf.PendingToolApprovals[0].ToolName != "second_write" || cf.PendingToolApprovals[0].Kind != "custom" {
		t.Fatalf("pendingToolApprovals = %+v", cf)
	}
	if len(cf.PendingToolResults) != 1 {
		t.Fatalf("pendingToolResults = %+v", cf.PendingToolResults)
	}
	pr := cf.PendingToolResults[0]
	if pr.ToolCallID != "host-1" || pr.ToolName != "first_write" || pr.Input != `{"value":"first"}` || pr.CompletedResult == nil || !reflect.DeepEqual(pr.CompletedResult.Output, map[string]interface{}{"value": "first"}) {
		t.Fatalf("pending result = %+v", pr)
	}
	session, err = a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sb, ResumeFrom: tsHARoundTrip(t, resumeFrom)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	completed, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session,
		Messages: append(continued.ResponseMessages(), tsHAApprovalMessage(secondIDs[0], true, ""))}})
	if err != nil {
		t.Fatal(err)
	}
	if err := completed.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	if firstExecute.Load() != 1 || secondExecute.Load() != 1 {
		t.Fatalf("execute first=%d second=%d, want 1/1", firstExecute.Load(), secondExecute.Load())
	}
	var host1, host2 []recordedToolResult
	for _, r := range mock.toolResults {
		switch r.ToolCallID {
		case "host-1":
			host1 = append(host1, r)
		case "host-2":
			host2 = append(host2, r)
		}
	}
	if len(host1) != 2 || len(host2) != 1 || !reflect.DeepEqual(host2[0].Output, map[string]interface{}{"value": "second"}) {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
	if session.HasUnfinishedTurn() {
		t.Fatal("session still has an unfinished turn")
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > continues a restored parallel approval batch with mixed UI decisions
func TestTSHarnessAgentContinuesRestoredParallelApprovalBatchWithMixedUIDecisions(t *testing.T) {
	var executed atomic.Int32
	mock := newMockHarness(mockHarnessOptions{
		script:         func(func(string, interface{})) []StreamPart { return nil },
		continueScript: finishEventsScript,
	})
	weather := types.Tool{Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			executed.Add(1)
			return map[string]interface{}{"city": in["city"]}, nil
		}}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"weather": weather}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	f := false
	cf, err := NewContinueTurnState("mock", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var assistant []types.ContentPart
	var tool []types.ContentPart
	for i, city := range []string{"Paris", "Tokyo"} {
		id, call := "approval-"+string(rune('0'+i)), "call-"+string(rune('0'+i))
		input := `{"city":"` + city + `"}`
		cf.PendingToolApprovals = append(cf.PendingToolApprovals, PendingToolApproval{ApprovalID: id, ToolCallID: call, ToolName: "weather", Input: input, Kind: "custom", ProviderExecuted: &f})
		assistant = append(assistant, types.ToolCallContent{ToolCallID: call, ToolName: "weather", Input: input},
			types.ToolApprovalRequestContent{ApprovalID: id, ToolCallID: call})
		if i == 0 {
			tool = append(tool, types.ToolApprovalResponseContent{ApprovalID: id, ToolCallID: call, Approved: true})
		} else {
			reason := "User denied the lookup."
			tool = append(tool, types.ToolApprovalResponseContent{ApprovalID: id, ToolCallID: call, Approved: false, Reason: reason},
				types.ToolResultContent{ToolCallID: call, ToolName: "weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: reason}})
		}
	}
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: testSandbox(), ContinueFrom: cf})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	result, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session,
		Messages: []types.Message{{Role: types.RoleAssistant, Content: assistant}, {Role: types.RoleTool, Content: tool}}}})
	if err != nil {
		t.Fatal(err)
	}
	var decisions []bool
	for {
		c, err := result.FullStream().Next()
		if err != nil {
			break
		}
		if c.Type == provider.ChunkTypeToolApprovalResponse && c.ToolApprovalResponse != nil {
			decisions = append(decisions, c.ToolApprovalResponse.Approved)
		}
	}
	if !reflect.DeepEqual(decisions, []bool{true, false}) {
		t.Fatalf("decisions = %v, want [true false]", decisions)
	}
	if executed.Load() != 1 {
		t.Fatalf("execute calls = %d, want 1", executed.Load())
	}
	denial := map[string]any{"type": "execution-denied", "reason": "User denied the lookup."}
	// recordedToolResult has no json tags; compare field by field.
	type row struct {
		ID     string
		Output any
		Result any
	}
	var rows []row
	for _, r := range mock.toolResults {
		rows = append(rows, row{r.ToolCallID, r85carryJSON(t, r.Output), r85carryJSON(t, r.ToolResult)})
	}
	wantRows := []row{
		{"call-0", map[string]any{"city": "Paris"}, nil},
		{"call-1", r85carryJSON(t, denial), r85carryJSON(t, map[string]any{"type": "tool-result", "toolCallId": "call-1", "toolName": "weather", "output": denial})},
	}
	if !reflect.DeepEqual(rows, wantRows) {
		t.Fatalf("toolResults = %#v, want %#v", rows, wantRows)
	}
	if session.HasUnfinishedTurn() {
		t.Fatal("session still has an unfinished turn")
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > retains an unechoed host result across repeated approval pauses and session resume
func TestTSHarnessAgentRetainsUnechoedHostResultAcrossRepeatedApprovalPausesAndSessionResume(t *testing.T) {
	tickets := []interface{}{map[string]interface{}{"id": "AI-23503"}}
	var executed atomic.Int32
	var continuations atomic.Int32
	var holds []chan struct{}
	var holdMu sync.Mutex
	t.Cleanup(func() {
		holdMu.Lock()
		defer holdMu.Unlock()
		for _, h := range holds {
			close(h)
		}
	})
	hostCall := func() *ToolCallPart {
		f := false
		return &ToolCallPart{ToolCallID: "host-1", ToolName: "listProjectTickets", Input: `{}`, ProviderExecuted: f}
	}
	bash := func(id, cmd string) *ToolCallPart {
		return &ToolCallPart{ToolCallID: id, ToolName: "bash", NativeName: "Bash", Input: cmd, ProviderExecuted: true}
	}
	mock := newMockHarness(mockHarnessOptions{
		builtinTools:     map[string]BuiltinTool{"bash": {Tool: r85carryBashTool(), NativeName: "Bash"}},
		supportsApproval: true,
		// TS promptDone applies to the prompt turn only; continuations resolve at once.
		promptDone: func() <-chan struct{} {
			holdMu.Lock()
			defer holdMu.Unlock()
			if len(holds) > 0 {
				return nil
			}
			h := make(chan struct{})
			holds = append(holds, h)
			return h
		},
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&StreamStartPart{ModelID: "claude-code-sequence"}, bash("bash-1", `{"command":"pwd"}`), hostCall(),
				&ToolApprovalRequestPart{ApprovalID: "bash-1", ToolCallID: "bash-1"}, hostInputBoundary(0)}
		},
		continueScript: func(func(string, interface{})) []StreamPart {
			if continuations.Add(1) == 1 {
				return []StreamPart{hostCall(), bash("bash-2", `{"command":"git status"}`),
					&ToolApprovalRequestPart{ApprovalID: "bash-2", ToolCallID: "bash-2"}, hostInputBoundary(0)}
			}
			result := &ToolResultPart{ToolCallID: "host-1", ToolName: "listProjectTickets", Result: tickets}
			return append([]StreamPart{hostCall(), result, result, hostCall()}, tsHAFinishToolCalls()...)
		},
	})
	list := types.Tool{Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed.Add(1)
			return tickets, nil
		}}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, PermissionMode: "allow-reads",
		UserTools:    map[string]types.Tool{"listProjectTickets": list},
		ToolApproval: ToolApprovalConfiguration{"listProjectTickets": ai.ToolApprovalStatusApproved}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sb := testSandbox()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session, Prompt: "Run Bash and list the project tickets in the same response."}})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	if !session.HasUnfinishedTurn() || executed.Load() != 1 || len(mock.toolResults) != 1 || mock.toolResults[0].ToolCallID != "host-1" || !reflect.DeepEqual(mock.toolResults[0].Output, tickets) {
		t.Fatalf("unfinished=%v executed=%d toolResults=%+v", session.HasUnfinishedTurn(), executed.Load(), mock.toolResults)
	}
	steps := first.Steps()
	if len(steps) == 0 || !reflect.DeepEqual(contentTypes(steps[0]), []string{"tool-call", "tool-call", "tool-approval-request", "tool-result"}) {
		t.Fatalf("first step content = %v", steps)
	}
	continued, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session,
		Messages: append(first.ResponseMessages(), tsHAApprovalMessage("bash-1", true, ""))}})
	if err != nil {
		t.Fatal(err)
	}
	if err := continued.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(mock.toolApprovals, []recordedApproval{{ApprovalID: "bash-1", Approved: true}}) {
		t.Fatalf("toolApprovals = %+v", mock.toolApprovals)
	}
	if executed.Load() != 1 || !session.HasUnfinishedTurn() || len(mock.toolResults) != 2 ||
		!reflect.DeepEqual(mock.toolResults[0], mock.toolResults[1]) || mock.toolResults[1].ToolCallID != "host-1" {
		t.Fatalf("executed=%d unfinished=%v toolResults=%+v", executed.Load(), session.HasUnfinishedTurn(), mock.toolResults)
	}
	for _, s := range continued.Steps() {
		if len(s.ToolResults) != 0 {
			t.Fatalf("continued step carries tool results: %+v", s.ToolResults)
		}
	}
	resumeFrom, err := session.Detach(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var prs []PendingToolResult
	if resumeFrom.ContinueFrom != nil {
		prs = resumeFrom.ContinueFrom.PendingToolResults
	}
	if len(prs) != 1 || prs[0].ToolCallID != "host-1" || prs[0].ToolName != "listProjectTickets" || prs[0].Input != "{}" ||
		prs[0].CompletedResult == nil || !reflect.DeepEqual(prs[0].CompletedResult.Output, tickets) {
		t.Fatalf("pendingToolResults = %+v", prs)
	}
	session, err = a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sb, ResumeFrom: tsHARoundTrip(t, resumeFrom)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	completed, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session,
		Messages: append(continued.ResponseMessages(), tsHAApprovalMessage("bash-2", true, ""))}})
	if err != nil {
		t.Fatal(err)
	}
	hostParts := 0
	for {
		c, err := completed.FullStream().Next()
		if err != nil {
			break
		}
		if (c.ToolCall != nil && c.ToolCall.ID == "host-1") || (c.ToolResult != nil && c.ToolResult.ToolCallID == "host-1") {
			hostParts++
		}
	}
	if executed.Load() != 1 || len(mock.toolResults) != 3 || !reflect.DeepEqual(mock.toolResults[2], mock.toolResults[0]) {
		t.Fatalf("executed=%d toolResults=%+v", executed.Load(), mock.toolResults)
	}
	if !reflect.DeepEqual(mock.toolApprovals, []recordedApproval{{ApprovalID: "bash-1", Approved: true}, {ApprovalID: "bash-2", Approved: true}}) {
		t.Fatalf("toolApprovals = %+v", mock.toolApprovals)
	}
	if session.HasUnfinishedTurn() || hostParts != 0 || completed.FinishReason() != types.FinishReasonToolCalls {
		t.Fatalf("unfinished=%v hostParts=%d finishReason=%v", session.HasUnfinishedTurn(), hostParts, completed.FinishReason())
	}
}
