package policy

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118 class sweep of W1: runtime.Goexit in caller code on an SDK goroutine.

// A policy client that calls Goexit: the evaluation goroutine ends, the call is
// a denial (no result), never a hang and never an approval.
func TestR118infraPolicyClientGoexitIsDenial(t *testing.T) {
	client := r117policyClient(func(context.Context, string, any) (any, error) {
		runtime.Goexit()
		return map[string]any{"decision": "allow"}, nil
	})
	c := newPolicyCaller(client, "p", -1, 0)
	for i := 0; i < 50; i++ {
		if res, err := c.call(context.Background(), 1); err == nil {
			t.Fatalf("iteration %d: a Goexit client produced %v", i, res)
		}
	}
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "1", ToolName: "a"}}
	if got := OPAPolicy(client, OPAPolicyOptions{Path: "p", Timeout: -1})(args); got.Status == types.ToolApprovalStatusApproved {
		t.Fatalf("OPAPolicy approved after a Goexit client: %+v", got)
	}
}

// OnDecision that calls Goexit does not stop later decisions from being
// delivered (the queue's goroutine ends; the queue must restart).
func TestR118infraShadowOnDecisionGoexitKeepsTheQueueAlive(t *testing.T) {
	var calls atomic.Int32
	delivered := make(chan int32, 64)
	cfg := ShadowOptions{Enforce: true, OnDecision: func(e PolicyDecisionEvent) {
		n := calls.Add(1)
		delivered <- n
		if n%2 == 1 {
			runtime.Goexit()
		}
	}}
	f := Shadow("approved", cfg)
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "1", ToolName: "a"}}
	const total = 20
	for i := 0; i < total; i++ {
		if got := f(args); got.Status != types.ToolApprovalStatusApproved {
			t.Fatalf("decision %d: %+v", i, got)
		}
	}
	for i := int32(1); i <= total; i++ {
		if n := <-delivered; n != i {
			t.Fatalf("event %d delivered as %d: lost or reordered after a Goexit", i, n)
		}
	}
}

type r118gxPanicValue struct{}

func (r118gxPanicValue) Error() string { runtime.Goexit(); return "" }

// A panic whose VALUE's Error method calls Goexit while the SDK formats it: the
// call is still a denial and nothing hangs (no timeout is set: a hang would be
// forever).
func TestR118infraPanicValueWithGoexitStringIsDenial(t *testing.T) {
	client := r117policyClient(func(context.Context, string, any) (any, error) { panic(r118gxPanicValue{}) })
	c := newPolicyCaller(client, "p", -1, 0)
	if _, err := c.call(context.Background(), 1); err == nil {
		t.Fatal("no error")
	}
}

// Approval functions that call Goexit, through every route the policy package
// runs them on: the call is a denial (never approved, never undecided).
func TestR118infraApprovalFunctionGoexitIsDenial(t *testing.T) {
	goexit := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		runtime.Goexit()
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	})
	single := types.SingleToolApprovalFunc(func(map[string]any, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		runtime.Goexit()
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	})
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "1", ToolName: "a", Arguments: map[string]any{"x": 1}}}
	tools := map[string]types.Tool{"a": {Name: "a"}}
	opaGoexit := NewOPAPolicy(r117policyClient(func(context.Context, string, any) (any, error) {
		return map[string]any{"decision": "allow"}, nil
	}), OPAPolicyOptions{Path: "p", Timeout: -1, ToInput: func(types.ToolApprovalOptions) any { runtime.Goexit(); return nil }})
	routes := map[string]func() types.ToolApprovalResult{
		"Shadow top": func() types.ToolApprovalResult { return Shadow(goexit, ShadowOptions{Enforce: true})(args) },
		"Shadow per-tool": func() types.ToolApprovalResult {
			return Shadow(map[string]any{"a": single}, ShadowOptions{Enforce: true})(args)
		},
		"Shadow per-tool func": func() types.ToolApprovalResult {
			return Shadow(map[string]any{"a": goexit}, ShadowOptions{Enforce: true})(args)
		},
		"WrapMCPTools func": func() types.ToolApprovalResult {
			return WrapMCPTools(tools, goexit).ToolApproval.(types.GenericToolApprovalFunc)(args)
		},
		"WrapMCPTools per-tool single": func() types.ToolApprovalResult {
			return WrapMCPTools(tools, map[string]any{"a": single}).ToolApproval.(map[string]any)["a"].(types.SingleToolApprovalFunc)(args.ToolCall.Arguments, types.SingleToolApprovalOptions{})
		},
		"OPA ToInput":              func() types.ToolApprovalResult { return opaGoexit.Func()(args) },
		"OPA ToInput under Shadow": func() types.ToolApprovalResult { return Shadow(opaGoexit, ShadowOptions{Enforce: true})(args) },
	}
	for name, f := range routes {
		got := f()
		if got.Status == types.ToolApprovalStatusApproved || got.Status == "" || got.Status == types.ToolApprovalStatusNotApplicable {
			t.Errorf("%s: Goexit gave %+v, want a denial", name, got)
		}
	}
}
