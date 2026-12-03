package policy

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r116e2eName string

// End to end through GenerateText: an enforced Shadow whose per-tool entry is a
// denial in any spelling must never run the tool.
func TestR116revpolicyEnforcedShadowDenialSpellingsDoNotRunTool(t *testing.T) {
	spellings := map[string]any{
		"decision-object typed status const": map[string]any{"type": types.ToolApprovalStatusDenied},
		"decision-object string denied":      map[string]any{"type": "denied"},
		"decision-object int type":           map[string]any{"type": 5},
		"decision-object bool type":          map[string]any{"type": true},
		"decision-object list type":          map[string]any{"type": []string{"denied"}},
		"decision-object other named string": map[string]any{"type": r116e2eName("denied")},
		"decision-object unknown string":     map[string]any{"type": "deny"},
		"string-map capitalised":             map[string]string{"type": "Denied"},
		"PolicyDecision unknown type":        PolicyDecision{Type: "deny"},
		"*PolicyDecision unknown type":       &PolicyDecision{Type: "deny"},
		"status string unknown":              "deny",
		"status const":                       types.ToolApprovalStatusDenied,
		"result denied":                      types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied},
	}
	for name, entry := range spellings {
		executed := false
		tool := types.Tool{Name: "danger", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed = true
			return "done", nil
		}}
		model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "danger", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls}, nil
		}}
		_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
			Model: model, Prompt: "go", Tools: []types.Tool{tool},
			ToolApproval: Shadow(map[string]any{"danger": entry}, ShadowOptions{Enforce: true}),
			StopWhen:     []ai.StopCondition{ai.IsStepCount(2)},
		})
		t.Logf("%-38s executed=%v err=%v", name, executed, err != nil)
		if executed {
			t.Errorf("%s: the tool ran", name)
		}
	}
}
