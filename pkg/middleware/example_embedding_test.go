//go:build tsportred

package middleware_test

import (
	"context"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The package documentation's embedding example: default headers and provider options for every
// embedding call of a model; the call's own values win.
func ExampleDefaultEmbeddingSettingsMiddleware() {
	model := &testutil.MockEmbeddingModel{}
	wrapped := middleware.WrapEmbeddingModel(model, []*middleware.EmbeddingModelMiddleware{
		middleware.DefaultEmbeddingSettingsMiddleware(&provider.EmbedModelOptions{
			Headers: map[string]string{"Custom-Header": "value"},
		}),
	}, nil, nil)
	_, _ = wrapped.DoEmbed(context.Background(), "hello", &provider.EmbedModelOptions{
		Headers: map[string]string{"Other": "x"},
	})
	fmt.Println(len(model.EmbedCalls))
	// Output: 1
}
