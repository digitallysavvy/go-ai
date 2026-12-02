package policy_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r115integRun runs one GenerateText tool round with the given call-level
// approval and reports whether the tool executed.
func r115integRun(t *testing.T, approval types.ToolApprovalConfig) bool {
	t.Helper()
	var ran, calls int32
	tool := types.Tool{
		Name: "danger",
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			atomic.AddInt32(&ran, 1)
			return "done", nil
		},
	}
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			if atomic.AddInt32(&calls, 1) == 1 {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "call_1", ToolName: "danger", Arguments: map[string]interface{}{"x": 1.0}}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			}
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	_, _ = ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:        model,
		Prompt:       "go",
		Tools:        []types.Tool{tool},
		ToolApproval: approval,
		StopWhen:     []ai.StopCondition{ai.IsStepCount(3)},
	})
	return atomic.LoadInt32(&ran) > 0
}

func r115integDeny(types.ToolApprovalOptions) types.ToolApprovalResult {
	return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
}

func r115integSingleDeny(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
	return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
}

type r115integGuard struct{ status types.ToolApprovalStatus }

func (g r115integGuard) Approve(types.ToolApprovalOptions) types.ToolApprovalResult {
	return types.ToolApprovalResult{Status: g.status}
}

// TestR115integShadowEnforceDeniesEveryApprovalForm: an enforced Shadow of a
// denying approval never runs the tool, whatever Go type carries the
// function: a literal, a declared function, a method value, a typed map of
// named or unnamed functions, a static denied status in a typed map, a
// function that returns an unknown status, or a value of a type pkg/ai does
// not accept (pkg/ai fails the call on those; Shadow used to turn them into
// not-applicable, which runs the tool).
func TestR115integShadowEnforceDeniesEveryApprovalForm(t *testing.T) {
	type unnamed = func(types.ToolApprovalOptions) types.ToolApprovalResult
	lit := func(o types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	}
	method := r115integGuard{types.ToolApprovalStatusDenied}.Approve
	rows := []struct {
		name     string
		approval types.ToolApprovalConfig
	}{
		{"literal", lit},
		{"named func", r115integDeny},
		{"method value", method},
		{"map[string]interface{} literal", map[string]interface{}{"danger": lit}},
		{"map[string]interface{} method value", map[string]interface{}{"danger": method}},
		{"map[string]interface{} single named func", map[string]interface{}{"danger": r115integSingleDeny}},
		{"map[string]GenericToolApprovalFunc", map[string]types.GenericToolApprovalFunc{"danger": r115integDeny}},
		{"map[string]SingleToolApprovalFunc", map[string]types.SingleToolApprovalFunc{"danger": r115integSingleDeny}},
		{"map of unnamed funcs, literal", map[string]unnamed{"danger": lit}},
		{"map of unnamed funcs, named func", map[string]unnamed{"danger": r115integDeny}},
		{"map of unnamed funcs, method value", map[string]unnamed{"danger": method}},
		{"map[string]ToolApprovalStatus denied", map[string]types.ToolApprovalStatus{"danger": types.ToolApprovalStatusDenied}},
		{"map[string]string denied", map[string]string{"danger": "denied"}},
		{"function returning an unknown status", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: "deny"}
		})},
		{"per-tool unknown static status", map[string]interface{}{"danger": "Denied"}},
		{"per-tool value of an unsupported type", map[string]interface{}{"danger": false}},
		{"config of an unsupported type (wrong signature)", func(context.Context) bool { return true }},
		{"config of an unsupported type (bool)", true},
	}
	for _, row := range rows {
		if r115integRun(t, policy.Shadow(row.approval, policy.ShadowOptions{Enforce: true})) {
			t.Errorf("%s: an enforced Shadow ran the tool", row.name)
		}
	}
	// Audit mode keeps running the tool (documented), and a no-opinion
	// function stays not-applicable (the tool runs: no approval required).
	if !r115integRun(t, policy.Shadow(map[string]types.GenericToolApprovalFunc{"danger": r115integDeny}, policy.ShadowOptions{})) {
		t.Error("audit mode must not block the tool")
	}
	if !r115integRun(t, policy.Shadow(map[string]types.GenericToolApprovalFunc{"other": r115integDeny}, policy.ShadowOptions{Enforce: true})) {
		t.Error("a tool the typed map does not name must stay not-applicable")
	}
	if !r115integRun(t, policy.Shadow(map[string]types.ToolApprovalStatus{"danger": types.ToolApprovalStatusApproved}, policy.ShadowOptions{Enforce: true})) {
		t.Error("an approved static status in a typed map must run the tool")
	}
}

// TestR115integWrapMCPToolsTypedMapsAndUnsupportedConfigs: a typed per-tool
// map is wrapped like map[string]interface{} (its no-opinion functions take
// the fallback, its denials stay denials), and a configuration of a type
// pkg/ai does not accept denies instead of taking an approving fallback.
func TestR115integWrapMCPToolsTypedMapsAndUnsupportedConfigs(t *testing.T) {
	tools := map[string]types.Tool{"danger": {Name: "danger"}}
	noOpinion := func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
	}
	approve := types.ToolApprovalStatusApproved
	rows := []struct {
		name     string
		approval types.ToolApprovalConfig
		fallback types.ToolApprovalStatus
		wantRun  bool
	}{
		{"typed map deny, fallback approved", map[string]types.GenericToolApprovalFunc{"danger": r115integDeny}, approve, false},
		{"typed map no opinion, fallback user-approval", map[string]types.GenericToolApprovalFunc{"danger": noOpinion}, types.ToolApprovalStatusUserApproval, false},
		{"typed map no opinion, fallback approved", map[string]types.GenericToolApprovalFunc{"danger": noOpinion}, approve, true},
		{"unsupported config, fallback approved", true, approve, false},
		{"nil config, fallback approved", nil, approve, true},
	}
	for _, row := range rows {
		w := policy.WrapMCPTools(tools, row.approval, row.fallback)
		if got := r115integRun(t, w.ToolApproval); got != row.wantRun {
			t.Errorf("%s: tool ran = %v, want %v", row.name, got, row.wantRun)
		}
	}
}
