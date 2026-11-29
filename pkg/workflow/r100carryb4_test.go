package workflow

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS withFinalStepFields: the root end event takes the final step's model and
// content (not the run's initial model, not every step's parts).
func TestR100carryb4RootEndEventUsesFinalStep(t *testing.T) {
	steps := []types.StepResult{
		{Model: types.StepModel{Provider: "p1", ModelID: "m1"}, Content: []types.ContentPart{types.TextContent{Text: "first"}}},
		{Model: types.StepModel{Provider: "p2", ModelID: "m2"}, Content: []types.ContentPart{types.TextContent{Text: "last"}}},
	}
	e := workflowRootEndEvent("c", nil, nil, "p0", "m0", types.FinishReasonStop, "last", steps, types.Usage{})
	if e.ModelProvider != "p2" || e.ModelID != "m2" {
		t.Fatalf("model = %s/%s, want p2/m2", e.ModelProvider, e.ModelID)
	}
	if len(e.Content) != 1 {
		t.Fatalf("content = %v, want the final step's only", e.Content)
	}
	if tc, ok := e.Content[0].(types.TextContent); !ok || tc.Text != "last" {
		t.Fatalf("content = %v", e.Content)
	}
	e = workflowRootEndEvent("c", nil, nil, "p0", "m0", types.FinishReasonStop, "", []types.StepResult{{}}, types.Usage{})
	if e.ModelProvider != "p0" || e.Content == nil {
		t.Fatalf("empty final step: model %s, content nil=%v", e.ModelProvider, e.Content == nil)
	}
}
