package policy

import (
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The TS clients answer null for "no result". Go denies a nil result (fail
// closed, documented), so these ports answer the explicit not-applicable the
// TS null stands for.

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools with an opaPolicy approval > keeps the user-approval default fallback
func TestTSPOWrapOPAKeepsUserApprovalDefaultFallback(t *testing.T) {
	r100carryaExpect(t, r100carryaDecideResponse(OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "agent/call/decision"})),
		"approved/", "user-approval/delete after read")
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools with an opaPolicy approval > keeps the approved fallback
func TestTSPOWrapOPAKeepsApprovedFallback(t *testing.T) {
	r100carryaExpect(t, r100carryaDecideResponse(OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "agent/call/decision"}), types.ToolApprovalStatusApproved),
		"approved/", "user-approval/delete after read")
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools with an opaPolicy approval > re-evaluation from messages > denies a re-evaluation the policy does not match in hard allowlist mode
func TestTSPOWrapOPADeniesUnmatchedReEvaluationInHardAllowlistMode(t *testing.T) {
	hard := WrapMCPTools(r100carryaTools(), OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "agent/call/decision"}), types.ToolApprovalStatusDenied).ToolApproval.(types.GenericToolApprovalFunc)
	// The call is one of the calls in the messages (same input map).
	input := map[string]interface{}{"arg": "b1"}
	call := portcarryCall("call-delete", "delete_backup", input)
	messages := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: call.ID, ToolName: call.ToolName, Arguments: input}}},
	}
	got := hard(types.ToolApprovalOptions{ToolCall: call, Messages: messages})
	r100carryaExpect(t, []types.ToolApprovalResult{got}, "denied/")
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools with an opaPolicy approval > does not add a reason to the bare approved fallback
func TestTSPOWrapOPABareApprovedFallbackHasNoReason(t *testing.T) {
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
	got := r100carryaDecideResponse(OPAPolicy(client, OPAPolicyOptions{Path: "agent/call/decision"}), types.ToolApprovalStatusApproved)
	if len(got) != 2 || got[0].Status != types.ToolApprovalStatusApproved || got[0].Reason != nil || got[1].Status != types.ToolApprovalStatusApproved || got[1].Reason != nil {
		t.Fatalf("results = %+v, want two bare approved", got)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools with an opaPolicy approval > applies the fallback per evaluation through optionalOpaPolicy
func TestTSPOWrapOptionalOPAAppliesFallbackPerEvaluation(t *testing.T) {
	approval := OptionalOPAPolicy(r100carryaClient(), OptionalOPAPolicyOptions{OPAPolicyOptions: OPAPolicyOptions{Path: "agent/call/decision"}})
	if approval == nil {
		t.Fatal("expected an approval")
	}
	r100carryaExpect(t, r100carryaDecideResponse(approval, types.ToolApprovalStatusDenied), "approved/", "denied/")
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools with an opaPolicy approval > reports the policy decision to shadow telemetry when a fallback applies
func TestTSPOWrapOPAReportsDecisionToShadowTelemetry(t *testing.T) {
	events := make(chan PolicyDecisionEvent, 4)
	shadowed := Shadow(OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "agent/call/decision"}), ShadowOptions{
		Enforce:    true,
		OnDecision: func(e PolicyDecisionEvent) { events <- e },
	})
	r100carryaExpect(t, r100carryaDecideResponse(shadowed, types.ToolApprovalStatusDenied), "approved/", "denied/")
	var got []PolicyDecision
	for len(got) < 2 {
		select {
		case e := <-events:
			got = append(got, e.Decision)
		case <-time.After(2 * time.Second):
			t.Fatalf("got %d of 2 events", len(got))
		}
	}
	want := []types.ToolApprovalStatus{types.ToolApprovalStatusApproved, types.ToolApprovalStatusNotApplicable}
	var gotTypes []types.ToolApprovalStatus
	for _, d := range got {
		gotTypes = append(gotTypes, d.Type)
	}
	if !reflect.DeepEqual(gotTypes, want) {
		t.Fatalf("decision types = %v, want %v", gotTypes, want)
	}
}

// TS: packages/policy-opa/src/wrap-mcp-tools.test.ts :: wrapMcpTools with an opaPolicy approval > applies the fallback per evaluation when the policy is in shadow mode
func TestTSPOWrapOPAAppliesFallbackInShadowMode(t *testing.T) {
	shadowed := Shadow(OPAPolicy(r100carryaClient(), OPAPolicyOptions{Path: "agent/call/decision"}), ShadowOptions{Enforce: true})
	r100carryaExpect(t, r100carryaDecideResponse(shadowed, types.ToolApprovalStatusDenied), "approved/", "denied/")
}
