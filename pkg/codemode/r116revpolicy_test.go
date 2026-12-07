package codemode

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116rpNeedsFn func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool
type r116rpMyStatus string

// r116revpolicy: every tool-level approval spelling x resolveNeedsApproval.
// The expected column is pkg/ai's outcome for the same value (the generated
// cross product in pkg/workflow): "user" needs approval, "run" needs none,
// "denied" fails the call with *ToolApprovalDeniedError, "err" fails with
// another error. A typed nil function is denied by pkg/ai (calling it
// panics, a panic is a denial); codemode must not run it unasked either.
func TestR116revpolicyCodemodeToolSettings(t *testing.T) {
	needs := func(b bool) func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
		return func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { return b }
	}
	legacy := func(b bool) func(context.Context, map[string]interface{}) bool {
		return func(context.Context, map[string]interface{}) bool { return b }
	}
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"nil", nil, "run"},
		{"true", true, "user"}, {"false", false, "run"},
		{"needs-literal-true", needs(true), "user"}, {"needs-literal-false", needs(false), "run"},
		{"needs-named-true", types.ToolNeedsApprovalFunc(needs(true)), "user"},
		{"legacy-literal-true", legacy(true), "user"}, {"legacy-literal-false", legacy(false), "run"},
		{"legacy-named-true", types.NeedsApprovalFunc(legacy(true)), "user"}, //nolint:staticcheck // testing deprecated NeedsApprovalFunc compatibility
		{"panic-named", types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { panic("x") }), "denied"},
		{"panic-literal", func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { panic("x") }, "denied"},
		{"typed-nil-needs", types.ToolNeedsApprovalFunc(nil), "denied"},
		{"typed-nil-legacy", types.NeedsApprovalFunc(nil), "denied"}, //nolint:staticcheck // testing deprecated NeedsApprovalFunc compatibility
		{"typed-nil-needs-literal", (func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool)(nil), "denied"},
		{"typed-nil-legacy-literal", (func(context.Context, map[string]interface{}) bool)(nil), "denied"},
		{"user-named", r116rpNeedsFn(needs(false)), "err"},
		{"wrong-sig", func() bool { return false }, "err"},
		{"int", 1, "err"}, {"struct", struct{}{}, "err"},
		{"result", types.ToolApprovalResult{Status: "denied"}, "err"},
		{"map", map[string]any{"type": "denied"}, "err"},
		{"generic-func", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "denied"}
		}), "err"},
		{"status-user", types.ToolApprovalStatusUserApproval, "user"},
		{"status-denied", types.ToolApprovalStatusDenied, "denied"},
		{"status-approved", types.ToolApprovalStatusApproved, "run"},
		{"status-na", types.ToolApprovalStatusNotApplicable, "run"},
		{"string-denied", "denied", "denied"},
		{"string-bogus", "bogus", "err"},
		{"mystatus", r116rpMyStatus("denied"), "err"},
	}
	for _, field := range []string{"ToolApproval", "NeedsApproval"} {
		for _, c := range cases {
			tool := types.Tool{Name: "t"}
			if field == "ToolApproval" {
				tool.ToolApproval = c.v
			} else {
				tool.NeedsApproval = c.v
			}
			got := func() (g string) {
				defer func() {
					if r := recover(); r != nil {
						g = fmt.Sprint("PANIC ", r)
					}
				}()
				n, err := resolveNeedsApproval(context.Background(), tool, "t", map[string]interface{}{}, types.ToolExecutionOptions{})
				var denied *ToolApprovalDeniedError
				switch {
				case errors.As(err, &denied):
					return "denied"
				case err != nil:
					return "err"
				case n:
					return "user"
				}
				return "run"
			}()
			if got != c.want {
				t.Errorf("%s %s: got %s want %s", field, c.name, got, c.want)
			}
		}
	}
}
