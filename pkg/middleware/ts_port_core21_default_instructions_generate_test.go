package middleware_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > wrapped model > should apply defaults once to every step of a multi-step generation
func TestTSPortCore21DefaultInstructionsEveryStep(t *testing.T) {
	var prompts []types.Prompt
	callCount := 0
	tool := types.Tool{
		Name:       "weather",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "sunny", nil
		},
	}
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			prompts = append(prompts, opts.Prompt)
			callCount++
			if callCount == 1 {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{}}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			}
			return &types.GenerateResult{Text: "Done.", FinishReason: types.FinishReasonStop}, nil
		},
	}
	wrapped := middleware.WrapLanguageModel(model, []*middleware.LanguageModelMiddleware{
		middleware.DefaultInstructionsMiddleware(middleware.DefaultInstructionsOptions{Instructions: "Default instructions"}),
	}, nil, nil)
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:    wrapped,
		Prompt:   "What is the weather?",
		Tools:    []types.Tool{tool},
		StopWhen: []ai.StopCondition{ai.IsStepCount(2)},
	})
	if err != nil {
		t.Fatalf("GenerateText: %v", err)
	}
	if len(prompts) != 2 {
		t.Fatalf("prompts = %d, want 2", len(prompts))
	}
	for i, p := range prompts {
		// Go idiom: the default is Prompt.System; it must appear once and no system message may be in Messages.
		n := 0
		for _, m := range p.Messages {
			if m.Role == types.RoleSystem {
				n++
			}
		}
		if p.System != "Default instructions" || n != 0 {
			t.Fatalf("step %d: System=%q system messages=%d, want the default exactly once", i, p.System, n)
		}
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > wrapped model > should let trusted system messages in message histories override defaults
func TestTSPortCore21DefaultInstructionsTrustedHistory(t *testing.T) {
	var got types.Prompt
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			got = opts.Prompt
			return &types.GenerateResult{Text: "Done.", FinishReason: types.FinishReasonStop}, nil
		},
	}
	wrapped := middleware.WrapLanguageModel(model, []*middleware.LanguageModelMiddleware{
		middleware.DefaultInstructionsMiddleware(middleware.DefaultInstructionsOptions{Instructions: "Default instructions"}),
	}, nil, nil)
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: wrapped,
		Messages: []types.Message{
			{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "Conversation instructions"}}},
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
		},
		AllowSystemInMessages: true,
	})
	if err != nil {
		t.Fatalf("GenerateText: %v", err)
	}
	want := []types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "Conversation instructions"}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
	}
	if got.System != "" || !reflect.DeepEqual(got.Messages, want) {
		t.Fatalf("prompt = %#v, want messages %#v and no default System", got, want)
	}
}
