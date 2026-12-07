package policy

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A typed nil approval object has no policy to ask: Shadow denies and
// WrapMCPTools (also through a Shadow around it) neither panics nor lets the
// tool run.
func TestR116revpolicyNilApprovalObjectsDeny(t *testing.T) {
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c", ToolName: "t"}}
	objects := map[string]any{
		"nil-shadow":         (*ShadowApproval)(nil),
		"nil-opa":            (*OPAApproval)(nil),
		"shadow-of-nil-opa":  NewShadow((*OPAApproval)(nil), ShadowOptions{Enforce: true}),
		"shadow-of-nil-shad": NewShadow((*ShadowApproval)(nil), ShadowOptions{Enforce: true}),
	}
	for name, a := range objects {
		t.Run(name, func(t *testing.T) {
			w := WrapMCPTools(map[string]types.Tool{"t": {Name: "t"}}, a, types.ToolApprovalStatusUserApproval)
			fn, ok := w.ToolApproval.(types.GenericToolApprovalFunc)
			if !ok {
				t.Fatalf("ToolApproval is %T", w.ToolApproval)
			}
			if got := fn(args).Status; got == types.ToolApprovalStatusApproved || got == types.ToolApprovalStatusNotApplicable {
				t.Fatalf("wrap: tool would run, status %q", got)
			}
		})
	}
	for _, a := range []any{(*ShadowApproval)(nil), (*OPAApproval)(nil)} {
		if got := Shadow(a, ShadowOptions{Enforce: true})(args).Status; got != types.ToolApprovalStatusDenied {
			t.Errorf("Shadow(%T nil) enforce = %q, want denied", a, got)
		}
	}
}

// A per-tool decision object whose type is not a status string is a denial,
// never "no opinion" (an enforced Shadow would let the tool run).
func TestR116revpolicyDecisionObjectsFailClosed(t *testing.T) {
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c", ToolName: "t"}}
	type myStatus string
	for name, c := range map[string]struct {
		v    any
		want types.ToolApprovalStatus
	}{
		"typed status":        {map[string]any{"type": types.ToolApprovalStatusDenied}, types.ToolApprovalStatusDenied},
		"typed status user":   {map[string]any{"type": types.ToolApprovalStatusUserApproval}, types.ToolApprovalStatusUserApproval},
		"int":                 {map[string]any{"type": 5}, types.ToolApprovalStatusDenied},
		"bool":                {map[string]any{"type": true}, types.ToolApprovalStatusDenied},
		"list":                {map[string]any{"type": []string{"denied"}}, types.ToolApprovalStatusDenied},
		"other named string":  {map[string]any{"type": myStatus("denied")}, types.ToolApprovalStatusDenied},
		"unknown string":      {map[string]any{"type": "deny"}, types.ToolApprovalStatusDenied},
		"unknown string map":  {map[string]string{"type": "Denied"}, types.ToolApprovalStatusDenied},
		"unknown in decision": {PolicyDecision{Type: "deny"}, types.ToolApprovalStatusDenied},
		"unknown in pointer":  {&PolicyDecision{Type: "deny"}, types.ToolApprovalStatusDenied},
		"nil type":            {map[string]any{"type": nil}, types.ToolApprovalStatusNotApplicable},
		"no type":             {map[string]any{}, types.ToolApprovalStatusNotApplicable},
		"empty type":          {map[string]any{"type": ""}, types.ToolApprovalStatusDenied}, // pkg/ai refuses the empty status string
		"approved keeps":      {map[string]any{"type": "approved"}, types.ToolApprovalStatusApproved},
	} {
		got := Shadow(map[string]any{"t": c.v}, ShadowOptions{Enforce: true})(args)
		if got.Status != c.want {
			t.Errorf("%s: status %q, want %q", name, got.Status, c.want)
		}
	}
}
