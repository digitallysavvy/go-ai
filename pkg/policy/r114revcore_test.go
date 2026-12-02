package policy

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r114revcorePanicClient struct{}

func (r114revcorePanicClient) Evaluate(context.Context, string, any) (any, error) {
	panic("r114 policy engine panic")
}

// A policy engine that panics while deciding is a denial, not a crash and
// never an approval.
func TestR114revcorePolicyPanicFailsClosed(t *testing.T) {
	a := NewOPAPolicy(r114revcorePanicClient{}, OPAPolicyOptions{Path: "p"})
	res := a.Func()(types.ToolApprovalOptions{ToolCall: types.ToolCall{ToolName: "t"}})
	if res.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("status = %q, want denied", res.Status)
	}
}

// The capability middleware drops every tool when the engine panics.
func TestR114revcoreCapabilityPanicDropsTools(t *testing.T) {
	mw := OPACapabilityMiddleware(r114revcorePanicClient{})
	params := &provider.GenerateOptions{Tools: []types.Tool{{Name: "a"}}}
	out, err := mw.TransformParams(context.Background(), "generate", params, nil)
	if err != nil || len(out.Tools) != 0 {
		t.Fatalf("tools = %v err = %v", out.Tools, err)
	}
}
