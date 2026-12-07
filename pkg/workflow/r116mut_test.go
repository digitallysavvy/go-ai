package workflow

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116mutHistory() []types.Message {
	return []types.Message{
		{Role: types.RoleSystem},
		{Role: types.RoleUser},
		{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "call-1"}}},
	}
}

func r116mutRoles(ms []types.Message) []types.MessageRole {
	var out []types.MessageRole
	for _, m := range ms {
		out = append(out, m.Role)
	}
	return out
}

// Which tools declare an approval setting on resume. A tool that declares one
// must be re-approved; one that does not is never gated.
// Kills workflow_agent.go workflowToolDeclaresApproval (nil guard, every
// status and function case, deleted switch clauses).
func TestR116mutWorkflowToolDeclaresApproval(t *testing.T) {
	needs := func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { return false }
	needsOld := func(context.Context, map[string]interface{}) bool { return false }
	cases := []struct {
		name string
		tool *types.Tool
		want bool
	}{
		{"nil tool", nil, false},
		{"no setting", &types.Tool{}, false},
		{"true", &types.Tool{ToolApproval: true}, true},
		{"false", &types.Tool{ToolApproval: false}, false},
		{"status user-approval", &types.Tool{ToolApproval: types.ToolApprovalStatusUserApproval}, true},
		{"status approved", &types.Tool{ToolApproval: types.ToolApprovalStatusApproved}, true},
		{"status denied", &types.Tool{ToolApproval: types.ToolApprovalStatusDenied}, true},
		{"status not-applicable", &types.Tool{ToolApproval: types.ToolApprovalStatusNotApplicable}, false},
		{"status empty", &types.Tool{ToolApproval: types.ToolApprovalStatus("")}, false},
		{"string user-approval", &types.Tool{ToolApproval: "user-approval"}, true},
		{"string approved", &types.Tool{ToolApproval: "approved"}, true},
		{"string denied", &types.Tool{ToolApproval: "denied"}, true},
		{"string not-applicable", &types.Tool{ToolApproval: "not-applicable"}, false},
		{"string unknown", &types.Tool{ToolApproval: "maybe"}, false},
		{"named func", &types.Tool{ToolApproval: types.ToolNeedsApprovalFunc(needs)}, true},
		{"named legacy func", &types.Tool{ToolApproval: types.NeedsApprovalFunc(needsOld)}, true}, //nolint:staticcheck // the legacy function type is the thing under test
		{"literal func", &types.Tool{ToolApproval: needs}, true},
		{"literal legacy func", &types.Tool{ToolApproval: needsOld}, true},
		{"other type", &types.Tool{ToolApproval: 42}, false},
		{"NeedsApproval used when ToolApproval is nil", &types.Tool{NeedsApproval: true}, true},
		{"ToolApproval wins over NeedsApproval", &types.Tool{ToolApproval: false, NeedsApproval: true}, false},
	}
	for _, c := range cases {
		if got := workflowToolDeclaresApproval(c.tool); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Every approval function form is wrapped to the named type and gets the tool
// callback messages (no system prompt, no assistant message holding the call);
// a value that is not a function is returned unchanged.
// Kills workflowApprovalValue / workflowToolApproval case deletions.
func TestR116mutWorkflowApprovalValueGivesCallbackMessages(t *testing.T) {
	want := []types.MessageRole{types.RoleUser}
	var got []types.MessageRole
	res := types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	call := types.ToolCall{ID: "call-1"}
	generic := func(o types.ToolApprovalOptions) types.ToolApprovalResult {
		got = r116mutRoles(o.Messages)
		return res
	}
	single := func(_ map[string]interface{}, o types.SingleToolApprovalOptions) types.ToolApprovalResult {
		got = r116mutRoles(o.Messages)
		return res
	}
	legacy := func(_ types.ToolCall, _ []types.Tool, m []types.Message, _ interface{}, _ map[string]interface{}) types.ToolApprovalResult {
		got = r116mutRoles(m)
		return res
	}
	invoke := func(v interface{}) types.ToolApprovalResult {
		switch f := v.(type) {
		case types.GenericToolApprovalFunc:
			return f(types.ToolApprovalOptions{ToolCall: call, Messages: r116mutHistory()})
		case types.SingleToolApprovalFunc:
			return f(nil, types.SingleToolApprovalOptions{ToolCallID: "call-1", Messages: r116mutHistory()})
		case types.ToolApprovalFunc: //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
			return f(call, nil, r116mutHistory(), nil, nil)
		}
		t.Fatalf("not wrapped to a named function type: %T", v)
		return types.ToolApprovalResult{}
	}
	forms := map[string]interface{}{
		"named generic":   types.GenericToolApprovalFunc(generic),
		"literal generic": generic,
		"named single":    types.SingleToolApprovalFunc(single),
		"literal single":  single,
		"named legacy":    types.ToolApprovalFunc(legacy), //nolint:staticcheck // testing deprecated ToolApprovalFunc compatibility
		"literal legacy":  legacy,
	}
	for name, form := range forms {
		got = nil
		if r := invoke(workflowApprovalValue(form)); r.Status != types.ToolApprovalStatusDenied {
			t.Errorf("%s: result %+v", name, r)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the function saw roles %v, want %v", name, got, want)
		}
		// The same forms inside both map shapes and under the default branch.
		got = nil
		m1 := workflowToolApproval(map[string]interface{}{"t": form}).(map[string]interface{})
		invoke(m1["t"])
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s in map[string]interface{}: roles %v", name, got)
		}
		got = nil
		m2 := workflowToolApproval(map[string]types.ToolApprovalValue{"t": form}).(map[string]types.ToolApprovalValue)
		invoke(m2["t"])
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s in map[string]ToolApprovalValue: roles %v", name, got)
		}
		got = nil
		invoke(workflowToolApproval(form))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s as the whole config: roles %v", name, got)
		}
	}
	if v := workflowApprovalValue(types.ToolApprovalStatusDenied); v != types.ToolApprovalStatusDenied {
		t.Errorf("a status was changed: %#v", v)
	}
	if workflowToolApproval(nil) != nil {
		t.Error("nil config must stay nil")
	}
}

// The tool callback messages: the system prompt always goes, the trailing
// assistant message goes only when it holds the call being handled.
// Kills workflowToolCallbackMessages and workflowMessageHoldsCall mutants.
func TestR116mutWorkflowToolCallbackMessages(t *testing.T) {
	user := types.Message{Role: types.RoleUser}
	sys := types.Message{Role: types.RoleSystem}
	byField := types.Message{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "x"}, {ID: "call-1"}}}
	byValue := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call-1"}}}
	byPointer := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{&types.ToolCallContent{ToolCallID: "call-1"}}}
	var nilPtr *types.ToolCallContent
	nilPointer := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{nilPtr}}
	other := types.Message{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "other"}}, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "other"}}}
	text := types.Message{Role: types.RoleAssistant}
	userLast := types.Message{Role: types.RoleUser, ToolCalls: []types.ToolCall{{ID: "call-1"}}}

	for name, held := range map[string]types.Message{"tool call field": byField, "value part": byValue, "pointer part": byPointer} {
		got := workflowToolCallbackMessages([]types.Message{sys, user, held}, "call-1")
		if !reflect.DeepEqual(r116mutRoles(got), []types.MessageRole{types.RoleUser}) {
			t.Errorf("%s: %v", name, r116mutRoles(got))
		}
	}
	for name, kept := range map[string]types.Message{"other call": other, "nil pointer part": nilPointer, "no call": text, "user message with the id": userLast} {
		got := workflowToolCallbackMessages([]types.Message{sys, user, kept}, "call-1")
		if len(got) != 2 || got[1].Role != kept.Role {
			t.Errorf("%s: last message must stay, got %v", name, r116mutRoles(got))
		}
	}
	// Only the trailing message is looked at; a system message in the middle goes.
	got := workflowToolCallbackMessages([]types.Message{byField, sys, user}, "call-1")
	if len(got) != 2 || got[0].Role != types.RoleAssistant {
		t.Errorf("middle: %v", r116mutRoles(got))
	}
	if got := workflowToolCallbackMessages(nil, "c"); got != nil {
		t.Errorf("nil in: %v", got)
	}
	if got := workflowToolCallbackMessages([]types.Message{}, "c"); got == nil || len(got) != 0 {
		t.Errorf("empty in: %#v", got)
	}
}
