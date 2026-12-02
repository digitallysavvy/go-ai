package codemode

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 114 integrator (coordinator ruling): the two places code mode calls a
// caller's approval function (OnApprovalRequired, and the tool's
// needs-approval function in resolveNeedsApproval) turn a panic into a
// denial (*ToolApprovalDeniedError naming the panic), not a tool failure; the
// tool does not run.
func TestR114integApprovalPanicDenies(t *testing.T) {
	approveAll := &Options{Approval: &ApprovalOptions{OnApprovalRequired: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		return Approved(), nil
	}}}
	panicking := &Options{Approval: &ApprovalOptions{OnApprovalRequired: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		panic("r114 boom")
	}}}
	needs := types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool { panic("r114 boom") })
	needsLegacy := types.NeedsApprovalFunc(func(context.Context, map[string]interface{}) bool { panic("r114 boom") }) //nolint:staticcheck // legacy form is one of the call sites
	for _, tc := range []struct {
		name    string
		setting interface{}
		opts    *Options
	}{
		{"OnApprovalRequired", true, panicking},
		{"tool needs-approval function", needs, approveAll},
		{"tool legacy needs-approval function", needsLegacy, approveAll},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ran atomic.Bool
			tools := ToolSet{"guarded": {
				Name:          "guarded",
				Parameters:    map[string]interface{}{"type": "object"},
				NeedsApproval: tc.setting,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					ran.Store(true)
					return "ran", nil
				},
			}}
			_, err := RunCodeMode(context.Background(), RunInput{JS: "return await tools.guarded({});", Tools: tools, Options: tc.opts})
			var denied *ToolApprovalDeniedError
			if !errors.As(err, &denied) || !strings.Contains(err.Error(), "approval function panicked: r114 boom") {
				t.Fatalf("err = %v (%T), want *ToolApprovalDeniedError naming the panic", err, err)
			}
			if ran.Load() {
				t.Fatal("the tool ran")
			}
		})
	}
}
