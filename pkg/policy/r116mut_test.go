package policy_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// An explicit nil entry for a tool is "no setting": the tool gets the
// fallback, never a nil approval (which would let it run unapproved).
// Kills pkg/policy/wrap_mcp_tools.go WrapMCPTools `ok && value != nil` -> `ok || value != nil`.
func TestR116mutWrapMCPToolsNilEntryTakesFallback(t *testing.T) {
	tools := map[string]types.Tool{"a": {Name: "a"}, "b": {Name: "b"}}
	got := policy.WrapMCPTools(tools, map[string]types.ToolApprovalValue{"a": nil}, types.ToolApprovalStatusDenied)
	m, ok := got.ToolApproval.(map[string]types.ToolApprovalValue)
	if !ok {
		t.Fatalf("approval is %T", got.ToolApproval)
	}
	for _, name := range []string{"a", "b"} {
		if m[name] != types.ToolApprovalStatusDenied {
			t.Errorf("%s: %#v, want the fallback %q", name, m[name], types.ToolApprovalStatusDenied)
		}
	}
	got2 := policy.WrapMCPTools(tools, map[string]interface{}{"a": nil}, types.ToolApprovalStatusDenied)
	m2 := got2.ToolApproval.(map[string]interface{})
	if m2["a"] != string(types.ToolApprovalStatusDenied) {
		t.Errorf("interface map: %#v", m2["a"])
	}
}

type r116mutClient struct{ result any }

func (c r116mutClient) Evaluate(context.Context, string, any) (any, error) { return c.result, nil }

func r116mutArgs() types.ToolApprovalOptions {
	return types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"k": "v"}}}
}

// Shadow without options runs in audit mode: no panic, effective approved.
// Kills shadow.go shadowFunc `len(opts) > 0` -> `>= 0` / `> -1`.
func TestR116mutShadowWithoutOptionsAudits(t *testing.T) {
	deny := func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	}
	got := policy.Shadow(deny)(r116mutArgs())
	if got.Status != types.ToolApprovalStatusApproved {
		t.Fatalf("%+v", got)
	}
}

func r116mutEnforced(t *testing.T, approval types.ToolApprovalConfig) (types.ToolApprovalResult, policy.PolicyDecisionEvent) {
	t.Helper()
	ch := make(chan policy.PolicyDecisionEvent, 1)
	got := policy.Shadow(approval, policy.ShadowOptions{Enforce: true, OnDecision: func(e policy.PolicyDecisionEvent) { ch <- e }})(r116mutArgs())
	return got, <-ch
}

// Every approval kind Shadow accepts is evaluated, not denied as unsupported:
// nil is "no opinion", an OPA approval and a nested Shadow are called, the
// legacy and per-tool function forms are called.
// Kills shadow.go evaluateApprovalConfig / evaluateApprovalValue case deletions.
func TestR116mutShadowEvaluatesEveryKind(t *testing.T) {
	approve := types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	asked := types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval}
	denied := types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	opaDeny := policy.NewOPAPolicy(r116mutClient{result: map[string]any{"decision": "deny"}}, policy.OPAPolicyOptions{Path: "p"})
	opaAllow := policy.NewOPAPolicy(r116mutClient{result: map[string]any{"decision": "allow"}}, policy.OPAPolicyOptions{Path: "p"})
	called := 0
	cases := []struct {
		name     string
		approval types.ToolApprovalConfig
		want     types.ToolApprovalStatus
	}{
		{"nil", nil, types.ToolApprovalStatusNotApplicable},
		{"opa allow", opaAllow, types.ToolApprovalStatusApproved},
		{"opa deny", opaDeny, types.ToolApprovalStatusDenied},
		{"nested shadow in audit mode approves", policy.NewShadow(func(types.ToolApprovalOptions) types.ToolApprovalResult { return denied }), types.ToolApprovalStatusApproved},
		{"generic", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { called++; return asked }), types.ToolApprovalStatusUserApproval},
		{"legacy", types.ToolApprovalFunc(func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // the legacy function type is the thing under test
			return denied
		}), types.ToolApprovalStatusDenied}, //nolint:staticcheck
		{"map of status", map[string]types.ToolApprovalValue{"t": types.ToolApprovalStatusDenied}, types.ToolApprovalStatusDenied},
		{"map of interface", map[string]interface{}{"t": "denied"}, types.ToolApprovalStatusDenied},
		{"map missing tool", map[string]interface{}{"other": "denied"}, types.ToolApprovalStatusNotApplicable},
		{"per-tool single", map[string]interface{}{"t": types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult { return denied })}, types.ToolApprovalStatusDenied},
		{"per-tool legacy", map[string]interface{}{"t": types.ToolApprovalFunc(func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // the legacy function type is the thing under test
			return denied
		})}, types.ToolApprovalStatusDenied}, //nolint:staticcheck
		{"per-tool generic", map[string]interface{}{"t": types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { return denied })}, types.ToolApprovalStatusDenied},
		{"per-tool result", map[string]interface{}{"t": denied}, types.ToolApprovalStatusDenied},
		{"per-tool result pointer", map[string]interface{}{"t": &denied}, types.ToolApprovalStatusDenied},
		{"per-tool decision", map[string]interface{}{"t": policy.PolicyDecision{Type: types.ToolApprovalStatusDenied}}, types.ToolApprovalStatusDenied},
		{"per-tool decision pointer", map[string]interface{}{"t": &policy.PolicyDecision{Type: types.ToolApprovalStatusDenied}}, types.ToolApprovalStatusDenied},
		{"per-tool object", map[string]interface{}{"t": map[string]any{"type": "denied"}}, types.ToolApprovalStatusDenied},
		{"per-tool string object", map[string]interface{}{"t": map[string]string{"type": "denied"}}, types.ToolApprovalStatusDenied},
		{"per-tool nil", map[string]interface{}{"t": nil}, types.ToolApprovalStatusNotApplicable},
		{"per-tool unsupported", map[string]interface{}{"t": 42}, types.ToolApprovalStatusDenied},
		{"unsupported", 42, types.ToolApprovalStatusDenied},
		{"unnamed legacy literal", func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult {
			return asked
		}, types.ToolApprovalStatusUserApproval},
		{"unnamed generic literal", func(types.ToolApprovalOptions) types.ToolApprovalResult { return asked }, types.ToolApprovalStatusUserApproval},
	}
	_ = approve
	for _, c := range cases {
		_, ev := r116mutEnforced(t, c.approval)
		if ev.Decision.Type != c.want {
			t.Errorf("%s: decision %q (%v), want %q", c.name, ev.Decision.Type, ev.Decision.Reason, c.want)
		}
	}
	if called != 1 {
		t.Errorf("generic function called %d times", called)
	}
}

// A value that is no approval configuration is denied with the unsupported-type
// reason (not by a recovered reflect panic), including a map that is not keyed
// by strings. Kills shadow.go stringKeyedLookup `rv.Kind() != reflect.Map ||
// rv.Type().Key().Kind() != reflect.String` -> `false` and `||` -> `&&`.
func TestR116mutShadowUnsupportedReason(t *testing.T) {
	for name, v := range map[string]types.ToolApprovalConfig{"int": 42, "int-keyed map": map[int]string{1: "denied"}, "struct": struct{}{}} {
		_, ev := r116mutEnforced(t, v)
		reason := fmt.Sprint(ev.Decision.Reason)
		if ev.Decision.Type != types.ToolApprovalStatusDenied || !strings.Contains(reason, "unsupported tool approval value of type") {
			t.Errorf("%s: %q %q", name, ev.Decision.Type, reason)
		}
	}
}
