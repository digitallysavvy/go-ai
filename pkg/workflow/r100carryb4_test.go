package workflow

import (
	"context"
	"strings"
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

// TS options.allowSystemInMessages ?? this.allowSystemInMessages: a call can
// turn an agent-level allowance off.
func TestR100carryb4CallOverridesAgentAllowSystemToFalse(t *testing.T) {
	msgs := []types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "sys"}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
	}
	off, on := false, true
	for _, stream := range []bool{false, true} {
		model := &r70SystemModel{}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: model, AllowSystemInMessages: true})
		if err != nil {
			t.Fatal(err)
		}
		if stream {
			_, err = a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: msgs, AllowSystemInMessagesOverride: &off})
		} else {
			_, err = a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: msgs, AllowSystemInMessagesOverride: &off})
		}
		if err == nil || !strings.Contains(err.Error(), "System messages are not allowed") {
			t.Fatalf("stream=%v: err = %v, want system messages rejected", stream, err)
		}
		b, err := NewWorkflowAgent(WorkflowAgent{Model: model})
		if err != nil {
			t.Fatal(err)
		}
		if stream {
			st, serr := b.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: msgs, AllowSystemInMessagesOverride: &on})
			if serr != nil {
				t.Fatalf("override true: %v", serr)
			}
			_ = st.ConsumeStream()
		} else if _, err := b.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: msgs, AllowSystemInMessagesOverride: &on}); err != nil {
			t.Fatalf("override true: %v", err)
		}
	}
}
