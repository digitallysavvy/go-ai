package ai

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestTSPortCore11TransformedToolInput: TS executeToolsFromStream sits after the
// experimental_transform stages, so the approval check, the execution
// callbacks, the tool itself and the recorded step see the transformed input.
func TestTSPortCore11TransformedToolInput(t *testing.T) {
	var mu sync.Mutex
	var approvalIn, executeIn, startIn, endIn string
	upper := func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type == provider.ChunkTypeToolCall && c.ToolCall != nil {
			tc := *c.ToolCall
			tc.Arguments = map[string]interface{}{"value": strings.ToUpper(tc.Arguments["value"].(string))}
			tc.RawArguments = ""
			c.ToolCall = &tc
		}
		return []provider.StreamChunk{c}
	}
	chunks := r87cstreamTwoStepChunks()
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model:                 r71streamModel(nil, chunks...),
		ExperimentalTransform: []StreamTransformFunc{upper},
		Prompt:                "test-input",
		StopWhen:              []StopCondition{StepCountIs(2)},
		Tools: []types.Tool{{
			Name:       "tool1",
			Parameters: r82streamValueSchema,
			ToolApproval: types.ToolNeedsApprovalFunc(func(_ context.Context, in map[string]interface{}, _ types.ToolNeedsApprovalOptions) bool {
				mu.Lock()
				defer mu.Unlock()
				approvalIn, _ = in["value"].(string)
				return false
			}),
			Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
				mu.Lock()
				defer mu.Unlock()
				executeIn, _ = in["value"].(string)
				return "ok", nil
			},
		}},
		OnToolCallStart: func(_ context.Context, e OnToolCallStartEvent) {
			mu.Lock()
			defer mu.Unlock()
			startIn, _ = e.ToolCall.Arguments["value"].(string)
		},
		OnToolCallFinish: func(_ context.Context, e OnToolCallFinishEvent) {
			mu.Lock()
			defer mu.Unlock()
			endIn, _ = e.ToolCall.Arguments["value"].(string)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	for name, got := range map[string]string{"approval": approvalIn, "execute": executeIn, "start": startIn, "end": endIn} {
		if got != "VALUE" {
			t.Errorf("%s saw input %q, want VALUE", name, got)
		}
	}
	steps := r.Steps()
	if len(steps) == 0 || len(steps[0].ToolCalls) != 1 || steps[0].ToolCalls[0].Arguments["value"] != "VALUE" {
		t.Errorf("step tool calls = %+v", steps)
	}
	if len(steps) > 0 && len(steps[0].ToolResults) == 1 && steps[0].ToolResults[0].Input["value"] != "VALUE" {
		t.Errorf("tool result input = %v", steps[0].ToolResults[0].Input)
	}
}
