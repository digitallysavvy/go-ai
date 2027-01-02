package policy

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy > serializes a non-Error throw into the deny reason
func TestTSPortCodexTailOPANonErrorThrow(t *testing.T) {
	client := r116v3Func(func(context.Context, string, any) (any, error) {
		panic(map[string]any{"code": "ERR_TIMEOUT"})
	})
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "agent/call/decision"})
	got := approve(types.ToolApprovalOptions{
		ToolCall: types.ToolCall{ID: "call-err", ToolName: "git", Arguments: map[string]any{}},
		Messages: []types.Message{},
	})
	if got.Status != types.ToolApprovalStatusDenied || got.Reason == nil || !strings.Contains(*got.Reason, "ERR_TIMEOUT") {
		t.Fatalf("decision = %+v, want denial with ERR_TIMEOUT", got)
	}
}
