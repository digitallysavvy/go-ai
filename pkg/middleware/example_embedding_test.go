package middleware_test

import (
	"context"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func floatPtr(f float64) *float64 { return &f }

// ExampleWrapProvider is the provider-wide example of the package documentation,
// with a mock provider in place of openai.New: default settings for every
// language model and default headers for every embedding model of the provider.
func ExampleWrapProvider() {
	var seen *provider.EmbedModelOptions
	p := &testutil.MockProvider{
		EmbeddingModelFunc: func(string) (provider.EmbeddingModel, error) {
			return &testutil.MockEmbeddingModel{DoEmbedFunc: func(_ context.Context, _ string, o *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
				seen = o
				return &types.EmbeddingResult{}, nil
			}}, nil
		},
	}
	wrapped := middleware.WrapProvider(p,
		[]*middleware.LanguageModelMiddleware{
			middleware.DefaultSettingsMiddleware(&provider.GenerateOptions{
				Temperature: floatPtr(0.7),
			}),
		},
		[]*middleware.EmbeddingModelMiddleware{
			middleware.DefaultEmbeddingSettingsMiddleware(&provider.EmbedModelOptions{
				Headers: map[string]string{"Custom-Header": "value"},
			}),
		},
	)
	model, _ := wrapped.EmbeddingModel("any")
	// the call's own header wins on a collision; the default fills the rest
	_, _ = model.DoEmbed(context.Background(), "hello", &provider.EmbedModelOptions{
		Headers: map[string]string{"Other": "x", "Custom-Header": "call"},
	})
	fmt.Println(seen.Headers["Other"], seen.Headers["Custom-Header"])
	_, _ = model.DoEmbed(context.Background(), "hello", nil)
	fmt.Println(seen.Headers)
	// Output:
	// x call
	// map[Custom-Header:value]
}
