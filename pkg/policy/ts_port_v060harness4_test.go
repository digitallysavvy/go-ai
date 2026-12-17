package policy

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The normalize-opa-decision.test.ts and opa-policy.test.ts cases that had no
// directive. The TS null and undefined results are in the red file: Go denies
// a nil result.

func TestTSPortH4NormalizeOPADecision(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  any
		want PolicyDecision
	}{
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > explicit decision form > maps "allow" to approved
		{"allow", map[string]any{"decision": "allow"}, PolicyDecision{Type: types.ToolApprovalStatusApproved}},
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > explicit decision form > carries reason through on allow
		{"allow with reason", map[string]any{"decision": "allow", "reason": "role match"}, PolicyDecision{Type: types.ToolApprovalStatusApproved, Reason: "role match"}},
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > explicit decision form > maps "deny" to denied with reason
		{"deny", map[string]any{"decision": "deny", "reason": "pushes require approval"}, PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: "pushes require approval"}},
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > explicit decision form > maps "requires-approval" to user-approval
		{"requires-approval", map[string]any{"decision": "requires-approval"}, PolicyDecision{Type: types.ToolApprovalStatusUserApproval}},
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > explicit decision form > carries reason through on requires-approval
		{"requires-approval with reason", map[string]any{"decision": "requires-approval", "reason": "requires operator review"}, PolicyDecision{Type: types.ToolApprovalStatusUserApproval, Reason: "requires operator review"}},
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > explicit decision form > maps "not-applicable" to not-applicable
		{"not-applicable", map[string]any{"decision": "not-applicable"}, PolicyDecision{Type: types.ToolApprovalStatusNotApplicable}},
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > legacy boolean form > maps { allow: true } to approved
		{"legacy allow", map[string]any{"allow": true}, PolicyDecision{Type: types.ToolApprovalStatusApproved}},
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > legacy boolean form > maps { allow: false, reason } to denied with reason
		{"legacy deny", map[string]any{"allow": false, "reason": "no rule matched"}, PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: "no rule matched"}},
		// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > legacy boolean form > maps { allow: true, reason } to approved with reason
		{"legacy allow with reason", map[string]any{"allow": true, "reason": "reviewer role"}, PolicyDecision{Type: types.ToolApprovalStatusApproved, Reason: "reviewer role"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeOPADecision(tc.raw); got != tc.want {
				t.Errorf("NormalizeOPADecision(%v) = %+v, want %+v", tc.raw, got, tc.want)
			}
		})
	}
}

// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > fallthrough > denies %s
func TestTSPortH4NormalizeOPADecisionFallthroughDenies(t *testing.T) {
	want := PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: "unrecognized OPA policy decision"}
	for name, raw := range map[string]any{
		"an unknown decision value":  map[string]any{"decision": "blocked"},
		"a non-boolean legacy value": map[string]any{"allow": "false"},
		"an unknown key":             map[string]any{"verdict": "deny"},
		"an unexpected nested shape": map[string]any{"result": map[string]any{"decision": "deny"}},
		"a primitive":                "yes",
	} {
		t.Run(name, func(t *testing.T) {
			if got := NormalizeOPADecision(raw); got != want {
				t.Errorf("NormalizeOPADecision(%v) = %+v, want %+v", raw, got, want)
			}
		})
	}
}

func tsPortH4Approve(t *testing.T, client PolicyClient, opts OPAPolicyOptions, call types.ToolCall, runtimeContext map[string]interface{}) types.ToolApprovalResult {
	t.Helper()
	approval := OPAPolicy(client, opts)
	return approval(types.ToolApprovalOptions{ToolCall: call, Messages: []types.Message{}, RuntimeContext: runtimeContext})
}

func tsPortH4Reason(r types.ToolApprovalResult) string {
	if r.Reason == nil {
		return ""
	}
	return *r.Reason
}

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy > returns a generic ToolApprovalConfiguration that normalizes an allow decision
func TestTSPortH4OPAPolicyNormalizesAllow(t *testing.T) {
	client := &stubClient{result: map[string]any{"decision": "allow"}}
	got := tsPortH4Approve(t, client, OPAPolicyOptions{Path: "agent/call/decision"},
		portcarryCall("call-1", "git", map[string]interface{}{"args": []interface{}{"status"}}), nil)
	if got.Status != types.ToolApprovalStatusApproved || got.Reason != nil {
		t.Errorf("approval = %+v, want a bare approved", got)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy > forwards a deny reason from the Rego output
func TestTSPortH4OPAPolicyForwardsDenyReason(t *testing.T) {
	client := &stubClient{result: map[string]any{"decision": "deny", "reason": "pushes require approval"}}
	got := tsPortH4Approve(t, client, OPAPolicyOptions{Path: "agent/call/decision"},
		portcarryCall("call-2", "git", map[string]interface{}{"args": []interface{}{"push"}}), nil)
	if got.Status != types.ToolApprovalStatusDenied || tsPortH4Reason(got) != "pushes require approval" {
		t.Errorf("approval = %+v, want denied with the reason", got)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy > maps requires-approval and forwards its reason
func TestTSPortH4OPAPolicyMapsRequiresApproval(t *testing.T) {
	client := &stubClient{result: map[string]any{"decision": "requires-approval", "reason": "requires operator review"}}
	got := tsPortH4Approve(t, client, OPAPolicyOptions{Path: "agent/call/decision"},
		portcarryCall("call-3", "kubectl", map[string]interface{}{"verb": "delete", "resource": "pod"}), nil)
	if got.Status != types.ToolApprovalStatusUserApproval || tsPortH4Reason(got) != "requires operator review" {
		t.Errorf("approval = %+v, want user-approval with the reason", got)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy > passes the default OPA input shape
func TestTSPortH4OPAPolicyDefaultInputShape(t *testing.T) {
	client := &stubClient{result: map[string]any{"decision": "allow"}}
	tsPortH4Approve(t, client, OPAPolicyOptions{Path: "p"},
		portcarryCall("call-direct", "git", map[string]interface{}{"args": []interface{}{"push"}}), map[string]interface{}{"role": "reviewer"})
	if len(client.calls) != 1 {
		t.Fatalf("evaluations = %d, want 1", len(client.calls))
	}
	want := DefaultOPAInput{
		Tool:           map[string]string{"name": "git"},
		Args:           map[string]interface{}{"args": []interface{}{"push"}},
		Messages:       []types.Message{},
		RuntimeContext: map[string]interface{}{"role": "reviewer"},
	}
	if client.calls[0].path != "p" || !reflect.DeepEqual(client.calls[0].input, want) {
		t.Errorf("evaluated %q with %#v, want p with %#v", client.calls[0].path, client.calls[0].input, want)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy > honors a custom toInput transformer
func TestTSPortH4OPAPolicyCustomToInput(t *testing.T) {
	client := &stubClient{result: map[string]any{"decision": "allow"}}
	tsPortH4Approve(t, client, OPAPolicyOptions{Path: "p", ToInput: func(o types.ToolApprovalOptions) any {
		principal, _ := o.RuntimeContext.(map[string]interface{})["role"].(string)
		return map[string]any{"action": o.ToolCall.ToolName, "principal": principal}
	}}, portcarryCall("call-4", "git", map[string]interface{}{"args": []interface{}{"status"}}), map[string]interface{}{"role": "reviewer"})
	want := map[string]any{"action": "git", "principal": "reviewer"}
	if len(client.calls) != 1 || client.calls[0].path != "p" || !reflect.DeepEqual(client.calls[0].input, want) {
		t.Errorf("evaluations = %#v, want one of p with %#v", client.calls, want)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy > fails closed (denies) when the client throws, without rejecting
func TestTSPortH4OPAPolicyFailsClosedWhenClientErrors(t *testing.T) {
	client := &stubClient{err: errors.New("OPA unreachable")}
	got := tsPortH4Approve(t, client, OPAPolicyOptions{Path: "agent/call/decision"},
		portcarryCall("call-err", "git", map[string]interface{}{"args": []interface{}{"push"}}), nil)
	if got.Status != types.ToolApprovalStatusDenied || !strings.Contains(tsPortH4Reason(got), "OPA unreachable") {
		t.Errorf("approval = %+v, want denied naming the client error", got)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: optionalOpaPolicy > delegates to opaPolicy when a client is supplied
func TestTSPortH4OptionalOPAPolicyDelegates(t *testing.T) {
	client := &stubClient{result: map[string]any{"decision": "allow"}}
	cfg := OptionalOPAPolicy(client, OptionalOPAPolicyOptions{OPAPolicyOptions: OPAPolicyOptions{Path: "agent/call/decision"}})
	fn, ok := cfg.(types.GenericToolApprovalFunc)
	if !ok {
		t.Fatalf("optional config = %T, want a generic approval function", cfg)
	}
	got := fn(types.ToolApprovalOptions{ToolCall: portcarryCall("call-1", "git", map[string]interface{}{"args": []interface{}{"status"}}), Messages: []types.Message{}})
	if got.Status != types.ToolApprovalStatusApproved || got.Reason != nil {
		t.Errorf("approval = %+v, want a bare approved", got)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools with an opaPolicy approval > re-evaluation from messages > keeps a user-approval request of a re-evaluation that matches
func TestTSPortH4WrapOPAKeepsMatchingReEvaluationUserApproval(t *testing.T) {
	hard := WrapMCPTools(r100carryaTools(), OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "agent/call/decision"}), types.ToolApprovalStatusDenied).ToolApproval.(types.GenericToolApprovalFunc)
	// The call is one of the calls in the messages (the same input map).
	input := map[string]interface{}{"arg": "b1"}
	read := portcarryCall("call-read", "read_config", map[string]interface{}{})
	del := portcarryCall("call-delete", "delete_backup", input)
	messages := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: read.ID, ToolName: read.ToolName, Arguments: read.Arguments},
			types.ToolCallContent{ToolCallID: del.ID, ToolName: del.ToolName, Arguments: input},
		}},
	}
	got := hard(types.ToolApprovalOptions{ToolCall: del, Messages: messages})
	r100carryaExpect(t, []types.ToolApprovalResult{got}, "user-approval/delete after read")
}
