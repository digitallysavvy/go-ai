package policy

import (
	"fmt"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS keys its WeakMap by the messages array, and an empty array has an
// identity. A Go empty slice with capacity does too (its backing array), so
// the earlier-call pass applies to it.
func TestR100carryaEmptySliceWithCapacityKeepsResponseIdentity(t *testing.T) {
	client := &portcarryClient{fn: func(string, any) (any, error) { return map[string]any{"decision": "allow"}, nil }}
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	messages := make([]types.Message, 0, 4)
	portcarryApprove(approve, portcarryCharge("c1", 1), messages)
	portcarryApprove(approve, portcarryCharge("c2", 1), messages)
	// First call: one evaluation. Second call: as passed, then with c1 appended.
	if len(client.calls) != 3 {
		t.Fatalf("evaluations = %d, want 3", len(client.calls))
	}
	if got := client.messages(2); len(got) != 1 || got[0].Role != types.RoleAssistant {
		t.Fatalf("second pass messages = %+v, want the earlier call appended", got)
	}
	// A different empty slice is another response: evaluated without it.
	other := make([]types.Message, 0, 4)
	portcarryApprove(approve, portcarryCharge("c3", 1), other)
	if len(client.calls) != 4 {
		t.Fatalf("evaluations = %d, want 4 (a new response has no earlier calls)", len(client.calls))
	}
}

// TS gives every `[]` its own identity, so calls with different empty arrays
// are unrelated and evaluated once each. Go slices without capacity have no
// identity; each call is evaluated alone and nothing passes between calls.
func TestR100carryaZeroCapacitySlicesAreEvaluatedSeparately(t *testing.T) {
	client := &portcarryClient{fn: func(_ string, in any) (any, error) {
		// Deny only the call whose own input says "evil"; a decision for one
		// input must never be returned for another.
		if in.(DefaultOPAInput).Args.(map[string]interface{})["amount"] == 666.0 {
			return map[string]any{"decision": "deny"}, nil
		}
		return map[string]any{"decision": "allow"}, nil
	}}
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	a := portcarryApprove(approve, portcarryCharge("c1", 666), nil)
	b := portcarryApprove(approve, portcarryCharge("c2", 1), []types.Message{})
	c := portcarryApprove(approve, portcarryCharge("c3", 666), make([]types.Message, 0))
	if a.Type != types.ToolApprovalStatusDenied || b.Type != types.ToolApprovalStatusApproved || c.Type != types.ToolApprovalStatusDenied {
		t.Fatalf("decisions %v %v %v", a.Type, b.Type, c.Type)
	}
	// One evaluation per call, none with earlier calls appended.
	if len(client.calls) != 3 {
		t.Fatalf("evaluations = %d, want 3", len(client.calls))
	}
	for i := range client.calls {
		if got := client.messages(i); len(got) != 0 {
			t.Fatalf("evaluation %d messages = %+v, want none", i, got)
		}
	}
}

// Concurrent runs that pass empty messages, on one policy or on two, never see
// each other's tool calls.
func TestR100carryaZeroCapacityConcurrentRunsDoNotShare(t *testing.T) {
	client := &portcarryClient{fn: func(string, any) (any, error) { return map[string]any{"decision": "allow"}, nil }}
	one := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	two := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn := one
			if i%2 == 1 {
				fn = two
			}
			portcarryApprove(fn, portcarryCharge(fmt.Sprint("c", i), 1), nil)
		}()
	}
	wg.Wait()
	if len(client.calls) != 20 {
		t.Fatalf("evaluations = %d, want 20 (no second pass with other runs' calls)", len(client.calls))
	}
	for i := range client.calls {
		if got := client.messages(i); len(got) != 0 {
			t.Fatalf("evaluation %d saw %+v from another run", i, got)
		}
	}
}

// ---- TS opa-policy.test.ts: tool call IDs that repeat (0b8cbfadb8) ----

// 'counts earlier tool calls when a response repeats a completed response'.
// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy with several tool calls in one response > counts earlier tool calls when a response repeats a completed response
func TestR100carryaRepeatedCompletedResponseCountsEarlierCalls(t *testing.T) {
	approval := OPAPolicy(portcarryBudget(100, false), OPAPolicyOptions{Path: "p"})
	conversation := append(portcarryMessages(),
		types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-0", ToolName: "charge", Arguments: map[string]interface{}{"amount": 30.0}},
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "charge", Arguments: map[string]interface{}{"amount": 30.0}},
		}},
		types.Message{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolResultContent{ToolCallID: "call-0", ToolName: "charge", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ok"}},
			types.ToolResultContent{ToolCallID: "call-1", ToolName: "charge", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ok"}},
		}})
	a := portcarryApprove(approval, portcarryCharge("call-0", 30), conversation)
	b := portcarryApprove(approval, portcarryCharge("call-1", 30), conversation)
	if portcarryStatus(a) != "approved/" || portcarryStatus(b) != "denied/conversation budget exceeded" {
		t.Fatalf("decisions %v %v", a, b)
	}
}

// 'counts an earlier tool call whose ID an unanswered tool call already used'.
// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy with several tool calls in one response > counts an earlier tool call whose ID an unanswered tool call already used
func TestR100carryaUnansweredToolCallIDIsNotAReEvaluation(t *testing.T) {
	approval := OPAPolicy(portcarryBudget(100, false), OPAPolicyOptions{Path: "p"})
	conversation := append(portcarryMessages(),
		types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-0", ToolName: "charge", Arguments: map[string]interface{}{"amount": 1.0}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-0", ToolCallID: "call-0"},
		}},
		types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "charge 99 twice instead"}}})
	a := portcarryApprove(approval, portcarryCharge("call-0", 99), conversation)
	b := portcarryApprove(approval, portcarryCharge("call-1", 99), conversation)
	if portcarryStatus(a) != "approved/" || portcarryStatus(b) != "denied/conversation budget exceeded" {
		t.Fatalf("decisions %v %v", a, b)
	}
}

// 'counts an earlier tool call whose ID an approved tool call without a result
// already used'.
// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy with several tool calls in one response > counts an earlier tool call whose ID an approved tool call without a result already used
func TestR100carryaApprovedWithoutResultToolCallIDIsNotAReEvaluation(t *testing.T) {
	approval := OPAPolicy(portcarryBudget(100, false), OPAPolicyOptions{Path: "p"})
	conversation := append(portcarryMessages(),
		types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-0", ToolName: "charge", Arguments: map[string]interface{}{"amount": 1.0}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-0", ToolCallID: "call-0"},
		}},
		types.Message{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-0", Approved: true},
		}})
	a := portcarryApprove(approval, portcarryCharge("call-0", 60), conversation)
	b := portcarryApprove(approval, portcarryCharge("call-1", 60), conversation)
	if portcarryStatus(a) != "approved/" || portcarryStatus(b) != "denied/conversation budget exceeded" {
		t.Fatalf("decisions %v %v", a, b)
	}
}

// 'evaluates once when the tool call is one of the tool calls in the messages':
// the evaluated messages are the conversation itself, both times.
func TestR100carryaReEvaluationSeesTheConversationUnchanged(t *testing.T) {
	c := &portcarryClient{fn: func(string, any) (any, error) { return map[string]any{"decision": "allow"}, nil }}
	approval := OPAPolicy(c, OPAPolicyOptions{Path: "p"})
	first, second := portcarryCharge("call-1", 60), portcarryCharge("call-2", 60)
	conversation := append(portcarryMessages(),
		types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "charge", Arguments: first.Arguments},
			types.ToolCallContent{ToolCallID: "call-2", ToolName: "charge", Arguments: second.Arguments},
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"},
			types.ToolApprovalRequestContent{ApprovalID: "approval-2", ToolCallID: "call-2"},
		}},
		types.Message{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true},
			types.ToolApprovalResponseContent{ApprovalID: "approval-2", Approved: true},
		}})
	portcarryApprove(approval, first, conversation)
	portcarryApprove(approval, second, conversation)
	if len(c.calls) != 2 {
		t.Fatalf("evaluations = %d, want 2", len(c.calls))
	}
	for i := range c.calls {
		if got := c.messages(i); len(got) != len(conversation) {
			t.Fatalf("evaluation %d saw %d messages, want the %d of the conversation", i, len(got), len(conversation))
		}
	}
}

// ---- TS wrap-mcp-tools.test.ts: wrapMcpTools with an opaPolicy approval (fac1d6a588) ----

func r100carryaContains(in DefaultOPAInput, name string) bool {
	for _, m := range in.Messages {
		for _, p := range m.Content {
			if tc, ok := p.(types.ToolCallContent); ok && tc.ToolName == name {
				return true
			}
		}
	}
	return false
}

// r100carryaClient is the TS wrap-mcp-tools.test.ts client: read_config is
// allowed, delete_backup is not-applicable on its own and asks for approval
// when the earlier read_config call is among the messages.
func r100carryaClient() *portcarryClient {
	return &portcarryClient{fn: func(_ string, input any) (any, error) {
		in := input.(DefaultOPAInput)
		switch in.Tool["name"] {
		case "read_config":
			return map[string]any{"decision": "allow"}, nil
		case "delete_backup":
			if r100carryaContains(in, "read_config") {
				return map[string]any{"decision": "requires-approval", "reason": "delete after read"}, nil
			}
		}
		return map[string]any{"decision": "not-applicable"}, nil
	}}
}

func r100carryaTools() map[string]types.Tool {
	return map[string]types.Tool{"read_config": {Name: "read_config"}, "delete_backup": {Name: "delete_backup"}}
}

// decideResponse: the SDK decides all tool calls of a response with the same
// messages (TS passes one empty array).
func r100carryaDecideResponse(approval types.ToolApprovalConfig, fallback ...types.ToolApprovalStatus) []types.ToolApprovalResult {
	wrapped := WrapMCPTools(r100carryaTools(), approval, fallback...).ToolApproval.(types.GenericToolApprovalFunc)
	messages := make([]types.Message, 0, 1) // one identity per response, as the one TS array
	var out []types.ToolApprovalResult
	for _, call := range []types.ToolCall{
		portcarryCall("call-read", "read_config", map[string]interface{}{}),
		portcarryCall("call-delete", "delete_backup", map[string]interface{}{"arg": "b1"}),
	} {
		out = append(out, wrapped(types.ToolApprovalOptions{ToolCall: call, Messages: messages}))
	}
	return out
}

func r100carryaResult(r types.ToolApprovalResult) string {
	reason := ""
	if r.Reason != nil {
		reason = *r.Reason
	}
	return string(r.Status) + "/" + reason
}

func r100carryaExpect(t *testing.T, got []types.ToolApprovalResult, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d results, want %d", len(got), len(want))
	}
	for i := range want {
		if r100carryaResult(got[i]) != want[i] {
			t.Fatalf("result %d = %s, want %s (all: %v)", i, r100carryaResult(got[i]), want[i], got)
		}
	}
}

func TestR100carryaWrapOPADefaultAndApprovedFallbacksKeepUserApproval(t *testing.T) {
	// 'keeps the user-approval default fallback'
	r100carryaExpect(t, r100carryaDecideResponse(OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "p"})),
		"approved/", "user-approval/delete after read")
	// 'keeps the approved fallback'
	r100carryaExpect(t, r100carryaDecideResponse(OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "p"}), types.ToolApprovalStatusApproved),
		"approved/", "user-approval/delete after read")
}

func TestR100carryaWrapOPAHardAllowlistWithSiblingAndAlone(t *testing.T) {
	// 'denies a not-applicable call in hard allowlist mode when the evaluation
	// with the sibling asks for approval'
	r100carryaExpect(t, r100carryaDecideResponse(OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "p"}), types.ToolApprovalStatusDenied),
		"approved/", "denied/")
	// 'applies the fallback to a call without sibling calls'
	wrapped := WrapMCPTools(r100carryaTools(), OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "p"}), types.ToolApprovalStatusDenied).ToolApproval.(types.GenericToolApprovalFunc)
	got := wrapped(types.ToolApprovalOptions{ToolCall: portcarryCall("call-delete", "delete_backup", map[string]interface{}{"arg": "b1"}), Messages: []types.Message{}})
	r100carryaExpect(t, []types.ToolApprovalResult{got}, "denied/")
}

// 're-evaluation from messages': the call is one of the calls in the messages
// (the same input map), so there is a single evaluation and the fallback applies.
func TestR100carryaWrapOPAReEvaluationFromMessages(t *testing.T) {
	deleteInput := map[string]interface{}{"arg": "b1"}
	deleteCall := portcarryCall("call-delete", "delete_backup", deleteInput)
	asCall := func(c types.ToolCall) types.ContentPart {
		return types.ToolCallContent{ToolCallID: c.ID, ToolName: c.ToolName, Arguments: c.Arguments}
	}
	hard := WrapMCPTools(r100carryaTools(), OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "p"}), types.ToolApprovalStatusDenied).ToolApproval.(types.GenericToolApprovalFunc)
	// 'denies a re-evaluation the policy does not match in hard allowlist mode'
	alone := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{asCall(deleteCall)}}}
	r100carryaExpect(t, []types.ToolApprovalResult{hard(types.ToolApprovalOptions{ToolCall: deleteCall, Messages: alone})}, "denied/")
	// 'keeps a user-approval request of a re-evaluation that matches'
	withRead := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{asCall(portcarryCall("call-read", "read_config", map[string]interface{}{})), asCall(deleteCall)}}}
	r100carryaExpect(t, []types.ToolApprovalResult{hard(types.ToolApprovalOptions{ToolCall: deleteCall, Messages: withRead})}, "user-approval/delete after read")
}

// 'does not add a reason to the bare approved fallback'.
func TestR100carryaWrapOPABareApprovedFallbackHasNoReason(t *testing.T) {
	client := &portcarryClient{fn: func(_ string, input any) (any, error) {
		in := input.(DefaultOPAInput)
		if in.Tool["name"] != "delete_backup" {
			return map[string]any{"decision": "allow"}, nil
		}
		if r100carryaContains(in, "read_config") {
			return map[string]any{"decision": "not-applicable"}, nil
		}
		return map[string]any{"decision": "allow", "reason": "backup owner approved"}, nil
	}}
	r100carryaExpect(t, r100carryaDecideResponse(OPAPolicy(client, OPAPolicyOptions{Path: "p"}), types.ToolApprovalStatusApproved),
		"approved/", "approved/")
}

// 'denies when the evaluation with the sibling is the not-applicable one'.
func TestR100carryaWrapOPADeniesWhenSiblingEvaluationIsNotApplicable(t *testing.T) {
	reverse := &portcarryClient{fn: func(_ string, input any) (any, error) {
		in := input.(DefaultOPAInput)
		if in.Tool["name"] != "delete_backup" {
			return map[string]any{"decision": "allow"}, nil
		}
		if r100carryaContains(in, "read_config") {
			return map[string]any{"decision": "not-applicable"}, nil
		}
		return map[string]any{"decision": "requires-approval", "reason": "delete"}, nil
	}}
	r100carryaExpect(t, r100carryaDecideResponse(OPAPolicy(reverse, OPAPolicyOptions{Path: "p"}), types.ToolApprovalStatusDenied),
		"approved/", "denied/")
}

// 'applies the fallback per evaluation through optionalOpaPolicy'.
func TestR100carryaWrapOptionalOPAPolicyAppliesFallbackPerEvaluation(t *testing.T) {
	approval := OptionalOPAPolicy(r100carryaClient(), OptionalOPAPolicyOptions{OPAPolicyOptions: OPAPolicyOptions{Path: "p"}})
	if approval == nil {
		t.Fatal("expected an approval")
	}
	r100carryaExpect(t, r100carryaDecideResponse(approval, types.ToolApprovalStatusDenied), "approved/", "denied/")
}

// 'reports the policy decision to shadow telemetry when a fallback applies' and
// 'applies the fallback per evaluation when the policy is in shadow mode'.
func TestR100carryaWrapShadowReportsThePolicyDecision(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	done := make(chan struct{}, 2)
	shadow := Shadow(OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "p"}), ShadowOptions{
		Enforce: true,
		OnDecision: func(e PolicyDecisionEvent) {
			mu.Lock()
			seen = append(seen, string(e.Decision.Type))
			mu.Unlock()
			done <- struct{}{}
		},
	})
	r100carryaExpect(t, r100carryaDecideResponse(shadow, types.ToolApprovalStatusDenied), "approved/", "denied/")
	<-done
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != "approved" || seen[1] != "not-applicable" {
		t.Fatalf("shadow decisions = %v, want [approved not-applicable]", seen)
	}
}
