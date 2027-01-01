package ai

import (
	"context"
	"math"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// A transform that leaves a tool call whose input cannot be encoded as JSON
// (a NaN) must not run the tool with input nobody validated: the call is
// invalid and reported as a tool error (ruling 24a, fail closed).
func TestCore12TransformUnencodableToolInputIsInvalid(t *testing.T) {
	var executed atomic.Int32
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", RawArguments: `{"value":"a"}`}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: &types.Usage{}},
		}), nil
	}}
	nan := func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type == provider.ChunkTypeToolCall && c.ToolCall != nil {
			tc := *c.ToolCall
			tc.Arguments = map[string]interface{}{"value": math.NaN()}
			tc.RawArguments = ""
			c.ToolCall = &tc
		}
		return []provider.StreamChunk{c}
	}
	res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p", ExperimentalTransform: []StreamTransformFunc{nan},
		Tools: []types.Tool{{Name: "t", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed.Add(1)
			return "ran", nil
		}}}})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.ConsumeStream()
	if n := executed.Load(); n != 0 {
		t.Errorf("tool executed %d times with an unencodable input, want 0", n)
	}
	steps := res.Steps()
	if len(steps) == 0 || len(steps[0].ToolCalls) != 1 || !steps[0].ToolCalls[0].Invalid || !IsInvalidToolInputError(steps[0].ToolCalls[0].Error) {
		t.Fatalf("steps %+v: want one invalid call with an InvalidToolInputError", steps)
	}
}
