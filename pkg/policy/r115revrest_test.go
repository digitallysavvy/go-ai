package policy

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR115revrestShadowEnforceUnnamedFuncLiteral(t *testing.T) {
	deny := func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	}
	denySingle := func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	}
	cases := map[string]types.ToolApprovalConfig{
		"literal":         deny,
		"named":           types.GenericToolApprovalFunc(deny),
		"map literal":     map[string]interface{}{"t": deny},
		"map single lit":  map[string]interface{}{"t": denySingle},
		"map single name": map[string]interface{}{"t": types.SingleToolApprovalFunc(denySingle)},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			got := Shadow(cfg, ShadowOptions{Enforce: true})(types.ToolApprovalOptions{ToolCall: types.ToolCall{ToolName: "t"}})
			if got.Status != types.ToolApprovalStatusDenied {
				t.Fatalf("enforced deny became %q", got.Status)
			}
		})
	}
}

func TestR115revrestWrapMCPToolsFallbackAppliesToUnnamedLiterals(t *testing.T) {
	noOpinion := func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
	}
	noOpinionSingle := func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{}
	}
	tools := map[string]types.Tool{"t": {Name: "t"}}
	opts := types.ToolApprovalOptions{ToolCall: types.ToolCall{ToolName: "t"}}
	// generic literal at the top level
	top := WrapMCPTools(tools, noOpinion).ToolApproval
	if fn, ok := top.(types.GenericToolApprovalFunc); ok {
		if got := fn(opts); got.Status != types.ToolApprovalStatusUserApproval {
			t.Fatalf("top-level literal: %q", got.Status)
		}
	}
	for name, cfg := range map[string]types.ToolApprovalConfig{
		"map literal":        map[string]interface{}{"t": noOpinion},
		"map single literal": map[string]interface{}{"t": noOpinionSingle},
	} {
		wrapped := WrapMCPTools(tools, cfg).ToolApproval.(map[string]interface{})["t"]
		var got types.ToolApprovalResult
		switch fn := wrapped.(type) {
		case types.GenericToolApprovalFunc:
			got = fn(opts)
		case types.SingleToolApprovalFunc:
			got = fn(nil, types.SingleToolApprovalOptions{})
		default:
			t.Fatalf("%s: wrapped value %T keeps a no-opinion literal unwrapped", name, wrapped)
		}
		if got.Status != types.ToolApprovalStatusUserApproval {
			t.Fatalf("%s: %q, want the fallback", name, got.Status)
		}
	}
}
