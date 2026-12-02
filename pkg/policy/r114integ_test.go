package policy

import (
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 114 integrator (coordinator ruling): a caller's approval function that
// panics inside Shadow or WrapMCPTools is a denial naming the panic, never a
// crash and never the fallback. One row per call site: evaluateApprovalConfig
// (generic, legacy), evaluateApprovalValue (single, generic, legacy per-tool
// entries in both map forms) and the three wrapPerToolApproval closures.
func TestR114integApprovalPanicInShadowAndWrapMCPToolsDenies(t *testing.T) {
	generic := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic("r114 boom") })
	legacy := types.ToolApprovalFunc(func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // legacy form is one of the call sites
		panic("r114 boom")
	})
	single := types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		panic("r114 boom")
	})
	configs := map[string]types.ToolApprovalConfig{
		"generic":           generic,
		"legacy":            legacy,
		"value map single":  map[string]types.ToolApprovalValue{"t": single},
		"value map generic": map[string]types.ToolApprovalValue{"t": generic},
		"value map legacy":  map[string]types.ToolApprovalValue{"t": legacy},
		"any map single":    map[string]interface{}{"t": single},
		"any map generic":   map[string]interface{}{"t": generic},
		"any map legacy":    map[string]interface{}{"t": legacy},
	}
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}
	check := func(t *testing.T, where string, res types.ToolApprovalResult) {
		t.Helper()
		if res.Status != types.ToolApprovalStatusDenied || res.Reason == nil || !strings.Contains(*res.Reason, "approval function panicked: r114 boom") {
			t.Errorf("%s: %+v, want denied naming the panic", where, res)
		}
	}
	for name, cfg := range configs {
		t.Run(name, func(t *testing.T) {
			check(t, "Shadow enforce", Shadow(cfg, ShadowOptions{Enforce: true})(args))
			check(t, "NewShadow enforce", NewShadow(cfg, ShadowOptions{Enforce: true}).Func()(args))

			// Audit mode reports the denial; its effective decision stays
			// approved, as for any other denial or policy error.
			var mu sync.Mutex
			var seen []PolicyDecisionEvent
			done := make(chan struct{})
			res := Shadow(cfg, ShadowOptions{OnDecision: func(e PolicyDecisionEvent) {
				mu.Lock()
				seen = append(seen, e)
				mu.Unlock()
				close(done)
			}})(args)
			<-done
			mu.Lock()
			if res.Status != types.ToolApprovalStatusApproved || len(seen) != 1 || seen[0].Decision.Type != types.ToolApprovalStatusDenied || !strings.Contains(seen[0].Decision.Reason, "panicked") {
				t.Errorf("Shadow audit: result %+v, events %+v", res, seen)
			}
			mu.Unlock()

			wrapped := WrapMCPTools(map[string]types.Tool{"t": {Name: "t"}}, cfg)
			switch v := wrapped.ToolApproval.(type) {
			case types.GenericToolApprovalFunc:
				check(t, "WrapMCPTools", v(args))
			case map[string]types.ToolApprovalValue:
				check(t, "WrapMCPTools per tool", r114integCall(t, v["t"], args))
			case map[string]interface{}:
				check(t, "WrapMCPTools per tool", r114integCall(t, v["t"], args))
			default:
				t.Fatalf("WrapMCPTools approval %T", v)
			}
		})
	}
}

func r114integCall(t *testing.T, v any, args types.ToolApprovalOptions) types.ToolApprovalResult {
	t.Helper()
	switch fn := v.(type) {
	case types.SingleToolApprovalFunc:
		return fn(args.ToolCall.Arguments, types.SingleToolApprovalOptions{ToolCallID: args.ToolCall.ID})
	case types.GenericToolApprovalFunc:
		return fn(args)
	case types.ToolApprovalFunc: //nolint:staticcheck // legacy form is one of the call sites
		return fn(args.ToolCall, args.Tools, args.Messages, args.RuntimeContext, args.ToolsContext)
	}
	t.Fatalf("per-tool value %T", v)
	return types.ToolApprovalResult{}
}
