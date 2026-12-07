package ai

// Round 116, sweep-dropped2, item 5 at the pkg/ai level: a tool call whose
// arguments text is cut off must never reach Tool.Execute, whatever Arguments
// the provider put beside the raw text (nil, an empty map, or a repaired prefix).
// GenerateText and StreamText, the three shapes a provider can return.

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestR116sweepdropped2CutToolArgumentsAreNeverExecuted(t *testing.T) {
	shapes := map[string]map[string]interface{}{
		"nil arguments":      nil,
		"empty arguments":    {},
		"repaired arguments": {"city": "Par"},
	}
	for name, args := range shapes {
		for _, stream := range []bool{false, true} {
			var executed int32
			tool := types.Tool{
				Name: "weather", Description: "d",
				Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}},
				Execute: func(ctx context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					atomic.AddInt32(&executed, 1)
					return "ok", nil
				},
			}
			call := types.ToolCall{ID: "c1", ToolName: "weather", Arguments: args, RawArguments: `{"city":"Par`}
			model := &testutil.MockLanguageModel{ToolSupport: true}
			if stream {
				model.DoStreamFunc = func(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeToolCall, ToolCall: &call},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
					}), nil
				}
				res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "weather?", Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(1)}})
				if err == nil {
					_, _ = res.ReadAll()
					_ = res.Close()
				}
			} else {
				model.DoGenerateFunc = func(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
				}
				_, _ = GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "weather?", Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(1)}})
			}
			if n := atomic.LoadInt32(&executed); n != 0 {
				t.Errorf("%s (stream=%v): the tool ran %d time(s) on a cut-off argument text", name, stream, n)
			}
		}
	}
}
