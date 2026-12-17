package ai

import (
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// collect-tool-approvals.test.ts. Go idiom: errors are returned, not thrown;
// the snapshot is compared through tsp9bApprovalSnapshot, which keeps every
// field the TS inline snapshot shows.

func tsp9bCall(id, value string) types.ToolCallContent {
	return types.ToolCallContent{ToolCallID: id, ToolName: "tool1", Arguments: map[string]interface{}{"value": value}}
}

func tsp9bRequest(approvalID, toolCallID string) types.ToolApprovalRequestContent {
	return types.ToolApprovalRequestContent{ApprovalID: approvalID, ToolCallID: toolCallID}
}

func tsp9bSingleCallMessages(toolContent ...types.ContentPart) []types.Message {
	return []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{tsp9bCall("call-1", "test-input"), tsp9bRequest("approval-id-1", "call-1")}},
		{Role: types.RoleTool, Content: toolContent},
	}
}

// tsp9bApprovalSnapshot renders the fields of the TS inline snapshot.
func tsp9bApprovalSnapshot(list []CollectedToolApproval) []map[string]interface{} {
	out := []map[string]interface{}{}
	for _, a := range list {
		s := map[string]interface{}{
			"approvalRequest":  map[string]interface{}{"approvalId": a.ApprovalRequest.ApprovalID, "toolCallId": a.ApprovalRequest.ToolCallID},
			"approvalResponse": map[string]interface{}{"approvalId": a.ApprovalResponse.ApprovalID, "approved": a.ApprovalResponse.Approved, "reason": a.ApprovalResponse.Reason},
			"toolCall":         map[string]interface{}{"input": a.ToolCall.Arguments, "toolCallId": a.ToolCall.ID, "toolName": a.ToolCall.ToolName},
		}
		if a.ExistingToolResult != nil {
			out := map[string]interface{}{}
			if o := a.ExistingToolResult.Output; o != nil {
				out = map[string]interface{}{"type": string(o.Type), "reason": o.Reason}
			}
			s["existingToolResult"] = map[string]interface{}{"output": out, "toolCallId": a.ExistingToolResult.ToolCallID, "toolName": a.ExistingToolResult.ToolName}
		}
		out = append(out, s)
	}
	return out
}

func tsp9bWantApproval(approvalID, toolCallID string, approved bool, reason, input string) map[string]interface{} {
	return map[string]interface{}{
		"approvalRequest":  map[string]interface{}{"approvalId": approvalID, "toolCallId": toolCallID},
		"approvalResponse": map[string]interface{}{"approvalId": approvalID, "approved": approved, "reason": reason},
		"toolCall":         map[string]interface{}{"input": map[string]interface{}{"value": input}, "toolCallId": toolCallID, "toolName": "tool1"},
	}
}

func tsp9bAssertCollected(t *testing.T, messages []types.Message, wantApproved, wantDenied []map[string]interface{}) {
	t.Helper()
	res, err := CollectToolApprovals(messages)
	if err != nil {
		t.Fatal(err)
	}
	if wantApproved == nil {
		wantApproved = []map[string]interface{}{}
	}
	if wantDenied == nil {
		wantDenied = []map[string]interface{}{}
	}
	if got := tsp9bApprovalSnapshot(res.ApprovedToolApprovals); !reflect.DeepEqual(got, wantApproved) {
		t.Errorf("approvedToolApprovals = %#v, want %#v", got, wantApproved)
	}
	if got := tsp9bApprovalSnapshot(res.DeniedToolApprovals); !reflect.DeepEqual(got, wantDenied) {
		t.Errorf("deniedToolApprovals = %#v, want %#v", got, wantDenied)
	}
}

func tsp9bAssertCollectError(t *testing.T, messages []types.Message, want string) {
	t.Helper()
	_, err := CollectToolApprovals(messages)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want one containing %q", err, want)
	}
}

func TestTSPortCore9b_CollectToolApprovals(t *testing.T) {
	textResult := types.ToolResultContent{ToolCallID: "call-1", ToolName: "tool1", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "test-output"}}
	deniedResponse := types.ToolApprovalResponseContent{ApprovalID: "approval-id-1", Approved: false, Reason: "test-reason"}

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should not return any tool approvals when the last message is not a tool message
	t.Run("last message not a tool message", func(t *testing.T) {
		tsp9bAssertCollected(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello, world!"}}}}, nil, nil)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should ignore approval request without response
	t.Run("request without response", func(t *testing.T) {
		tsp9bAssertCollected(t, tsp9bSingleCallMessages(), nil, nil)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should return approved approval with approved response
	t.Run("approved response", func(t *testing.T) {
		tsp9bAssertCollected(t, tsp9bSingleCallMessages(types.ToolApprovalResponseContent{ApprovalID: "approval-id-1", Approved: true}),
			[]map[string]interface{}{tsp9bWantApproval("approval-id-1", "call-1", true, "", "test-input")}, nil)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should return processed approval with approved response and tool result
	t.Run("approved response with tool result", func(t *testing.T) {
		tsp9bAssertCollected(t, tsp9bSingleCallMessages(types.ToolApprovalResponseContent{ApprovalID: "approval-id-1", Approved: true}, textResult), nil, nil)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should return denied approval with denied response
	t.Run("denied response", func(t *testing.T) {
		tsp9bAssertCollected(t, tsp9bSingleCallMessages(deniedResponse), nil,
			[]map[string]interface{}{tsp9bWantApproval("approval-id-1", "call-1", false, "test-reason", "test-input")})
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should return denied approval with an execution-denied tool result
	t.Run("denied response with execution-denied result", func(t *testing.T) {
		want := tsp9bWantApproval("approval-id-1", "call-1", false, "test-reason", "test-input")
		want["existingToolResult"] = map[string]interface{}{
			"output":     map[string]interface{}{"type": "execution-denied", "reason": "test-reason"},
			"toolCallId": "call-1", "toolName": "tool1",
		}
		tsp9bAssertCollected(t, tsp9bSingleCallMessages(deniedResponse, types.ToolResultContent{
			ToolCallID: "call-1", ToolName: "tool1",
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "test-reason", ReasonSet: true},
		}), nil, []map[string]interface{}{want})
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should ignore denied approval with a non-denial tool result
	t.Run("denied response with non-denial result", func(t *testing.T) {
		tsp9bAssertCollected(t, tsp9bSingleCallMessages(deniedResponse, textResult), nil, nil)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should throw when approval response has unknown approvalId
	t.Run("unknown approval id", func(t *testing.T) {
		tsp9bAssertCollectError(t, tsp9bSingleCallMessages(types.ToolApprovalResponseContent{ApprovalID: "unknown-approval-id", Approved: true}),
			`Tool approval response references unknown approvalId: "unknown-approval-id"`)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should throw when referenced tool call does not exist
	t.Run("referenced tool call missing", func(t *testing.T) {
		tsp9bAssertCollectError(t, []types.Message{
			{Role: types.RoleAssistant, Content: []types.ContentPart{tsp9bRequest("approval-id-1", "call-that-does-not-exist")}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "approval-id-1", Approved: true}}},
		}, `Tool call "call-that-does-not-exist" not found for approval request "approval-id-1".`)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should throw for an unknown approvalId that matches the inherited object property "%s"
	t.Run("unknown approval id named like an inherited property", func(t *testing.T) {
		for _, approvalID := range []string{"toString", "constructor", "valueOf", "__proto__"} {
			t.Run(approvalID, func(t *testing.T) {
				tsp9bAssertCollectError(t, []types.Message{
					{Role: types.RoleAssistant, Content: []types.ContentPart{tsp9bCall("call-1", "test-input")}},
					{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: approvalID, Approved: true}}},
				}, `Tool approval response references unknown approvalId: "`+approvalID+`"`)
			})
		}
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should collect pending approvals and denied approvals with execution-denied results
	t.Run("pending and denied approvals with execution-denied results", func(t *testing.T) {
		var assistant []types.ContentPart
		for _, n := range []string{"1", "2", "3", "4", "5", "6"} {
			assistant = append(assistant, tsp9bCall("call-approval-"+n, "test-input-"+n), tsp9bRequest("approval-id-"+n, "call-approval-"+n))
		}
		messages := []types.Message{
			{Role: types.RoleAssistant, Content: assistant},
			{Role: types.RoleTool, Content: []types.ContentPart{
				types.ToolApprovalResponseContent{ApprovalID: "approval-id-1", Approved: true},
				types.ToolApprovalResponseContent{ApprovalID: "approval-id-2", Approved: true},
				types.ToolApprovalResponseContent{ApprovalID: "approval-id-3", Approved: false, Reason: "test-reason"},
				types.ToolApprovalResponseContent{ApprovalID: "approval-id-4", Approved: false},
				types.ToolApprovalResponseContent{ApprovalID: "approval-id-5", Approved: true},
				types.ToolResultContent{ToolCallID: "call-approval-5", ToolName: "tool1", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "test-output-5"}},
				types.ToolApprovalResponseContent{ApprovalID: "approval-id-6", Approved: false},
				types.ToolResultContent{ToolCallID: "call-approval-6", ToolName: "tool1", Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied}},
			}},
		}
		denied6 := tsp9bWantApproval("approval-id-6", "call-approval-6", false, "", "test-input-6")
		denied6["existingToolResult"] = map[string]interface{}{
			"output":     map[string]interface{}{"type": "execution-denied", "reason": ""},
			"toolCallId": "call-approval-6", "toolName": "tool1",
		}
		tsp9bAssertCollected(t, messages,
			[]map[string]interface{}{
				tsp9bWantApproval("approval-id-1", "call-approval-1", true, "", "test-input-1"),
				tsp9bWantApproval("approval-id-2", "call-approval-2", true, "", "test-input-2"),
			},
			[]map[string]interface{}{
				tsp9bWantApproval("approval-id-3", "call-approval-3", false, "test-reason", "test-input-3"),
				tsp9bWantApproval("approval-id-4", "call-approval-4", false, "", "test-input-4"),
				denied6,
			})
	})
}
