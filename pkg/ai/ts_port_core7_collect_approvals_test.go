package ai

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > should return approved calls in model order with split assistant messages: %s
func TestTSPortCore7_CollectApprovalsModelOrder(t *testing.T) {
	for _, split := range []bool{false, true} {
		t.Run(strconv.FormatBool(split), func(t *testing.T) {
			// Numeric IDs must follow model order, not map-key or response order.
			ids := []string{"10", "2", "1"}
			var calls, requests []types.ContentPart
			for _, id := range ids {
				calls = append(calls, types.ToolCallContent{ToolCallID: id, ToolName: "tool1", Input: "{}", Arguments: map[string]interface{}{}})
			}
			var responses []types.ContentPart
			for i := len(ids) - 1; i >= 0; i-- {
				requests = append(requests, types.ToolApprovalRequestContent{ApprovalID: "approval-" + ids[i], ToolCallID: ids[i]})
				responses = append(responses, types.ToolApprovalResponseContent{ApprovalID: "approval-" + ids[i], Approved: true})
			}
			var assistant []types.Message
			if split {
				assistant = []types.Message{
					{Role: types.RoleAssistant, Content: []types.ContentPart{calls[0]}},
					{Role: types.RoleAssistant, Content: append(append([]types.ContentPart{}, calls[1:]...), requests...)},
				}
			} else {
				assistant = []types.Message{{Role: types.RoleAssistant, Content: append(append([]types.ContentPart{}, calls...), requests...)}}
			}
			res, err := CollectToolApprovals(append(assistant, types.Message{Role: types.RoleTool, Content: responses}))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, a := range res.ApprovedToolApprovals {
				got = append(got, a.ToolCall.ID)
			}
			if !reflect.DeepEqual(got, ids) {
				t.Fatalf("approved call ids = %v, want %v", got, ids)
			}
		})
	}
}

func TestTSPortCore7_CollectApprovalsRepeatedResponses(t *testing.T) {
	response1 := types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true}
	collect := func(t *testing.T, responses []types.ToolApprovalResponseContent, results ...types.ContentPart) []types.ToolApprovalResponseContent {
		t.Helper()
		var toolContent []types.ContentPart
		for _, r := range responses {
			toolContent = append(toolContent, r)
		}
		toolContent = append(toolContent, results...)
		res, err := CollectToolApprovals([]types.Message{
			{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "call-1", ToolName: "tool1", Input: "{}", Arguments: map[string]interface{}{}},
				types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"},
				types.ToolApprovalRequestContent{ApprovalID: "approval-2", ToolCallID: "call-1"},
			}},
			{Role: types.RoleTool, Content: toolContent},
		})
		if err != nil {
			t.Fatal(err)
		}
		var out []types.ToolApprovalResponseContent
		for _, a := range append(append([]CollectedToolApproval{}, res.ApprovedToolApprovals...), res.DeniedToolApprovals...) {
			out = append(out, a.ApprovalResponse)
		}
		return out
	}
	assertOnly := func(t *testing.T, got []types.ToolApprovalResponseContent, want types.ToolApprovalResponseContent) {
		t.Helper()
		if len(got) != 1 || got[0].ApprovalID != want.ApprovalID || got[0].Approved != want.Approved || got[0].Reason != want.Reason || got[0].ProviderExecuted != want.ProviderExecuted {
			t.Fatalf("collected = %+v, want only %+v", got, want)
		}
	}

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > repeated approval responses > should collect an identical response once when approved is %s
	for _, approved := range []bool{true, false} {
		t.Run("identical "+strconv.FormatBool(approved), func(t *testing.T) {
			r := response1
			r.Approved = approved
			assertOnly(t, collect(t, []types.ToolApprovalResponseContent{r, r}), r)
		})
	}

	for name, replay := range map[string]types.ToolApprovalResponseContent{
		"reason":           {ApprovalID: "approval-1", Approved: true, Reason: "replayed"},
		"providerExecuted": {ApprovalID: "approval-1", Approved: true, ProviderExecuted: false, ProviderExecutedSet: true},
	} {
		// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > repeated approval responses > should ignore a replayed decision with different metadata: %j
		t.Run("replay "+name, func(t *testing.T) {
			assertOnly(t, collect(t, []types.ToolApprovalResponseContent{response1, replay}), response1)
		})
	}

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > repeated approval responses > should keep the first of conflicting decisions
	t.Run("conflicting decisions", func(t *testing.T) {
		denial := response1
		denial.Approved = false
		assertOnly(t, collect(t, []types.ToolApprovalResponseContent{response1, denial}), response1)
		assertOnly(t, collect(t, []types.ToolApprovalResponseContent{denial, response1}), denial)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > repeated approval responses > should collect one response per tool call across approval IDs
	t.Run("one response per tool call across approval ids", func(t *testing.T) {
		response2 := response1
		response2.ApprovalID = "approval-2"
		assertOnly(t, collect(t, []types.ToolApprovalResponseContent{response1, response2}), response1)
	})

	// TS: packages/ai/src/generate-text/collect-tool-approvals.test.ts :: collectToolApprovals > repeated approval responses > should collect a denial with an existing execution-denied result once
	t.Run("denial with existing execution-denied result", func(t *testing.T) {
		denial := response1
		denial.Approved = false
		got := collect(t, []types.ToolApprovalResponseContent{denial, denial}, types.ToolResultContent{
			ToolCallID: "call-1", ToolName: "tool1",
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied},
		})
		assertOnly(t, got, denial)
	})
}
