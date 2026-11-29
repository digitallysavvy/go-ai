package ai_test

import (
	"context"
	"fmt"
	"iter"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type shoutInput struct {
	Words []string `json:"words"`
	Loud  bool     `json:"loud"`
}

func ExampleNewTool() {
	tool, err := ai.NewTool("shout", "Join words, optionally in capitals",
		func(ctx context.Context, in shoutInput, _ types.ToolExecutionOptions) (string, error) {
			text := strings.Join(in.Words, " ")
			if in.Loud {
				text = strings.ToUpper(text)
			}
			return text, nil
		})
	if err != nil {
		panic(err)
	}
	// The model's input arrives as decoded JSON; execute receives shoutInput.
	out, _ := tool.Execute(context.Background(), map[string]interface{}{
		"words": []interface{}{"hello", "go"},
		"loud":  true,
	}, types.ToolExecutionOptions{})
	fmt.Println(out)
	// Output: HELLO GO
}

func ExampleMustNewTool() {
	weather := ai.MustNewTool("weather", "Look up the weather",
		func(ctx context.Context, in struct {
			City string `json:"city"`
		}, _ types.ToolExecutionOptions) (map[string]any, error) {
			return map[string]any{"city": in.City, "tempC": 21}, nil
		})

	calls := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				return &types.GenerateResult{
					ToolCalls:    []types.ToolCall{{ID: "1", ToolName: "weather", RawArguments: `{"city":"Oslo"}`}},
					FinishReason: types.FinishReasonToolCalls,
				}, nil
			}
			return &types.GenerateResult{Text: "It is 21C in Oslo.", FinishReason: types.FinishReasonStop}, nil
		},
	}
	result, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:    model,
		Prompt:   "Weather in Oslo?",
		Tools:    []types.Tool{weather},
		StopWhen: []ai.StopCondition{ai.StepCountIs(3)},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(result.Text)
	// Output: It is 21C in Oslo.
}

func ExampleWithToolSchema() {
	type search struct {
		Query string `json:"query"`
	}
	run := func(opts ...ai.ToolOption) bool {
		tool := ai.MustNewTool("search", "Search",
			func(ctx context.Context, in search, _ types.ToolExecutionOptions) (string, error) {
				return in.Query, nil
			}, opts...)
		_, err := tool.ValidateInput(map[string]interface{}{})
		return err == nil
	}
	// The default schema is ai.SchemaFor: a field without omitempty is required.
	fmt.Println(run())
	// A hand-written schema replaces it.
	fmt.Println(run(ai.WithToolSchema(schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}},
	}))))
	// Output:
	// false
	// true
}

func ExampleNewStreamingTool() {
	type countInput struct {
		To int `json:"to"`
	}
	tool, err := ai.NewStreamingTool("count", "Count up",
		func(ctx context.Context, in countInput, _ types.ToolExecutionOptions) iter.Seq2[int, error] {
			return func(yield func(int, error) bool) {
				for i := 1; i <= in.To; i++ {
					if !yield(i, nil) {
						return
					}
				}
			}
		})
	if err != nil {
		panic(err)
	}
	out, _ := tool.Execute(context.Background(), map[string]interface{}{"to": 3.0}, types.ToolExecutionOptions{
		OnPreliminaryResult: func(o interface{}) { fmt.Println("preliminary", o) },
	})
	fmt.Println("final", out)
	// Output:
	// preliminary 1
	// preliminary 2
	// preliminary 3
	// final 3
}

func ExampleMustNewStreamingTool() {
	tool := ai.MustNewStreamingTool("steps", "Report progress",
		func(ctx context.Context, in struct{}, _ types.ToolExecutionOptions) iter.Seq2[string, error] {
			return func(yield func(string, error) bool) {
				_ = yield("loading", nil) && yield("done", nil)
			}
		})
	out, _ := tool.Execute(context.Background(), map[string]interface{}{}, types.ToolExecutionOptions{})
	fmt.Println(out)
	// Output: done
}
