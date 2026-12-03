package ai

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r116crcoreSandbox struct{ id string }

// PrepareStep returns an unset (typed nil) sandbox / runtime context: TS
// `prepareStepResult.experimental_sandbox ?? sandbox` keeps the step's own.
func TestR116crcorePrepareStepTypedNilKeepsStepValues(t *testing.T) {
	var nilSandbox *r116crcoreSandbox
	var nilCtx map[string]any
	var nilModel *testutil.MockLanguageModel
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var seenSandbox, seenCtx []any
			tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
					mu.Lock()
					seenSandbox = append(seenSandbox, o.ExperimentalSandbox)
					seenCtx = append(seenCtx, o.RuntimeContext)
					mu.Unlock()
					return "ok", nil
				}}
			call := types.ToolCall{ID: "1", ToolName: "t", Arguments: map[string]interface{}{}, RawArguments: `{}`}
			step := 0
			prepare := func(_ context.Context, _ PrepareStepOptions) PrepareStepOptions {
				return PrepareStepOptions{ExperimentalSandbox: nilSandbox, RuntimeContext: nilCtx, Model: nilModel}
			}
			sb := &r116crcoreSandbox{"caller"}
			rc := map[string]any{"role": "admin"}
			model := &testutil.MockLanguageModel{
				DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					mu.Lock()
					step++
					s := step
					mu.Unlock()
					if s <= 2 {
						return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
					}
					return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
				},
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					mu.Lock()
					step++
					s := step
					mu.Unlock()
					if s <= 2 {
						return testutil.NewMockTextStream([]provider.StreamChunk{
							{Type: provider.ChunkTypeToolCall, ToolCall: &call},
							{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}), nil
					}
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeText, Text: "done"},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
				},
			}
			if mode == "generate" {
				_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool},
					StopWhen: []StopCondition{StepCountIs(4)}, ExperimentalSandbox: sb, RuntimeContext: rc, PrepareStep: prepare})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool},
					StopWhen: []StopCondition{StepCountIs(4)}, ExperimentalSandbox: sb, RuntimeContext: rc, PrepareStep: prepare})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := res.ReadAll(); err != nil {
					t.Fatal(err)
				}
			}
			if len(seenSandbox) != 2 {
				t.Fatalf("tool ran %d times", len(seenSandbox))
			}
			for i := range seenSandbox {
				if seenSandbox[i] != any(sb) {
					t.Errorf("step %d: the caller's sandbox was replaced by %#v", i+1, seenSandbox[i])
				}
				if m, _ := seenCtx[i].(map[string]any); m["role"] != "admin" {
					t.Errorf("step %d: the caller's runtime context was replaced by %#v", i+1, seenCtx[i])
				}
			}
		})
	}
}
