package policy

import (
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func shadowFixedApproval(status types.ToolApprovalStatus, reason string) types.GenericToolApprovalFunc {
	return func(types.ToolApprovalOptions) types.ToolApprovalResult {
		r := types.ToolApprovalResult{Status: status}
		if reason != "" {
			r.Reason = &reason
		}
		return r
	}
}

// shadowEvents collects the events of one Shadow in a buffered channel.
func shadowEvents() (chan PolicyDecisionEvent, func(PolicyDecisionEvent)) {
	ch := make(chan PolicyDecisionEvent, 16)
	return ch, func(e PolicyDecisionEvent) { ch <- e }
}

func shadowWait(t *testing.T, ch chan PolicyDecisionEvent, n int) []PolicyDecisionEvent {
	t.Helper()
	var out []PolicyDecisionEvent
	for len(out) < n {
		select {
		case e := <-ch:
			out = append(out, e)
		case <-time.After(2 * time.Second):
			t.Fatalf("got %d of %d events", len(out), n)
		}
	}
	return out
}

func shadowDecisionTypes(events []PolicyDecisionEvent) []PolicyDecision {
	var out []PolicyDecision
	for _, e := range events {
		out = append(out, e.Decision)
	}
	return out
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > reports the policy decision but acts as approved by default
func TestTSPOShadowReportsDecisionButActsApproved(t *testing.T) {
	ch, on := shadowEvents()
	wrapped := Shadow(shadowFixedApproval(types.ToolApprovalStatusDenied, "pushes"), ShadowOptions{OnDecision: on})
	got := wrapped(approvalArgs("git", map[string]interface{}{"args": []interface{}{"push"}}))
	if got.Status != types.ToolApprovalStatusApproved || got.Reason != nil {
		t.Fatalf("status = %+v, want exactly approved", got)
	}
	events := shadowWait(t, ch, 1)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	e := events[0]
	if e.ToolCall.ToolName != "git" || e.ToolCall.ToolCallID != "call-git" || !reflect.DeepEqual(e.ToolCall.Input, map[string]interface{}{"args": []interface{}{"push"}}) {
		t.Fatalf("toolCall = %+v", e.ToolCall)
	}
	if e.Decision != (PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: "pushes"}) || e.Enforced || e.Effective != (PolicyDecision{Type: types.ToolApprovalStatusApproved}) {
		t.Fatalf("event = %+v", e)
	}
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > enforces the real decision when enforce: true
func TestTSPOShadowEnforcesRealDecision(t *testing.T) {
	ch, on := shadowEvents()
	wrapped := Shadow(shadowFixedApproval(types.ToolApprovalStatusDenied, "pushes"), ShadowOptions{Enforce: true, OnDecision: on})
	got := wrapped(approvalArgs("git", map[string]interface{}{"args": []interface{}{"push"}}))
	if got.Status != types.ToolApprovalStatusDenied || got.Reason == nil || *got.Reason != "pushes" {
		t.Fatalf("status = %+v, want denied pushes", got)
	}
	e := shadowWait(t, ch, 1)[0]
	want := PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: "pushes"}
	if e.Decision != want || !e.Enforced || e.Effective != want {
		t.Fatalf("event = %+v", e)
	}
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > reports approve decisions too (full audit trail)
func TestTSPOShadowReportsApproveDecisions(t *testing.T) {
	ch, on := shadowEvents()
	wrapped := Shadow(types.ToolApprovalStatusApproved, ShadowOptions{OnDecision: on})
	wrapped(approvalArgs("search", nil))
	e := shadowWait(t, ch, 1)[0]
	approved := PolicyDecision{Type: types.ToolApprovalStatusApproved}
	if e.Decision != approved || e.Enforced || e.Effective != approved {
		t.Fatalf("event = %+v", e)
	}
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > normalizes string statuses to the narrow object form
func TestTSPOShadowNormalizesStringStatuses(t *testing.T) {
	ch, on := shadowEvents()
	wrapped := Shadow(types.ToolApprovalStatusUserApproval, ShadowOptions{OnDecision: on})
	wrapped(approvalArgs("kubectl", nil))
	if got := shadowWait(t, ch, 1)[0].Decision; got != (PolicyDecision{Type: types.ToolApprovalStatusUserApproval}) {
		t.Fatalf("decision = %+v", got)
	}
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > handles per-tool-map approvals and looks up the right entry
func TestTSPOShadowPerToolMapLooksUpTheRightEntry(t *testing.T) {
	ch, on := shadowEvents()
	wrapped := Shadow(map[string]interface{}{
		"git":    map[string]interface{}{"type": "denied", "reason": "no git in shadow"},
		"search": types.ToolApprovalStatusApproved,
	}, ShadowOptions{OnDecision: on})
	for _, name := range []string{"git", "search", "undeclared"} {
		wrapped(approvalArgs(name, nil))
	}
	want := []PolicyDecision{
		{Type: types.ToolApprovalStatusDenied, Reason: "no git in shadow"},
		{Type: types.ToolApprovalStatusApproved},
		{Type: types.ToolApprovalStatusNotApplicable},
	}
	if got := shadowDecisionTypes(shadowWait(t, ch, 3)); !reflect.DeepEqual(got, want) {
		t.Fatalf("decisions = %+v, want %+v", got, want)
	}
}

// Go maps do not inherit Object.prototype members, so the prototype hazard
// itself cannot occur; the TS inputs (constructor, toString, valueOf as
// unconfigured tool names) are used and must report not-applicable.
// TS: packages/policy-opa/src/shadow.test.ts :: shadow > treats per-tool-map tool names that match inherited object properties as unconfigured
func TestTSPOShadowInheritedPropertyNamesAreUnconfigured(t *testing.T) {
	ch, on := shadowEvents()
	wrapped := Shadow(map[string]interface{}{"search": types.ToolApprovalStatusApproved}, ShadowOptions{OnDecision: on})
	for _, name := range []string{"constructor", "toString", "valueOf"} {
		wrapped(approvalArgs(name, nil))
	}
	na := PolicyDecision{Type: types.ToolApprovalStatusNotApplicable}
	if got := shadowDecisionTypes(shadowWait(t, ch, 3)); !reflect.DeepEqual(got, []PolicyDecision{na, na, na}) {
		t.Fatalf("decisions = %+v", got)
	}
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > swallows errors thrown from onDecision so enforcement is unaffected
func TestTSPOShadowSwallowsOnDecisionFailure(t *testing.T) {
	called := make(chan struct{}, 1)
	wrapped := Shadow(shadowFixedApproval(types.ToolApprovalStatusDenied, ""), ShadowOptions{
		Enforce: true,
		OnDecision: func(PolicyDecisionEvent) {
			called <- struct{}{}
			panic("telemetry pipeline is down")
		},
	})
	got := wrapped(approvalArgs("git", nil))
	if got.Status != types.ToolApprovalStatusDenied || got.Reason != nil {
		t.Fatalf("status = %+v, want exactly denied", got)
	}
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatal("onDecision was not called")
	}
	time.Sleep(20 * time.Millisecond)
	// The shadow still decides after the telemetry failure.
	if again := wrapped(approvalArgs("git", nil)); again.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("second status = %+v", again)
	}
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > works with no onDecision callback (silent shadow)
func TestTSPOShadowWorksWithoutOnDecision(t *testing.T) {
	wrapped := Shadow(shadowFixedApproval(types.ToolApprovalStatusDenied, ""))
	if got := wrapped(approvalArgs("git", nil)); got.Status != types.ToolApprovalStatusApproved {
		t.Fatalf("status = %+v, want approved", got)
	}
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > does not block on a slow onDecision callback
func TestTSPOShadowDoesNotBlockOnSlowOnDecision(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	wrapped := Shadow(shadowFixedApproval(types.ToolApprovalStatusApproved, ""), ShadowOptions{
		OnDecision: func(PolicyDecisionEvent) { <-release },
	})
	start := time.Now()
	if got := wrapped(approvalArgs("fast", nil)); got.Status != types.ToolApprovalStatusApproved {
		t.Fatalf("status = %+v", got)
	}
	if elapsed := time.Since(start); elapsed >= 50*time.Millisecond {
		t.Fatalf("approval took %v with a callback that never returns", elapsed)
	}
}

// TS: packages/policy-opa/src/shadow.test.ts :: shadow > records timestamps as ISO 8601
func TestTSPOShadowRecordsISOTimestamps(t *testing.T) {
	ch, on := shadowEvents()
	wrapped := Shadow(shadowFixedApproval(types.ToolApprovalStatusApproved, ""), ShadowOptions{OnDecision: on})
	wrapped(approvalArgs("whatever", nil))
	ts := shadowWait(t, ch, 1)[0].Timestamp
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}`).MatchString(ts) {
		t.Fatalf("timestamp = %q", ts)
	}
}
