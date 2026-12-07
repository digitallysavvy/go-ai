package providerutils

import (
	"context"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// EmbedSingle adapts a batch-capable provider.EmbeddingModel's DoEmbedMany for
// a single-input DoEmbed call. It returns an error instead of panicking when
// the provider returns a 2xx response with no embeddings, and forwards Usage,
// Warnings, ProviderMetadata, and the first Response entry.
func EmbedSingle(ctx context.Context, m provider.EmbeddingModel, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	result, err := m.DoEmbedMany(ctx, []string{input}, opts)
	if err != nil {
		return nil, err
	}
	if result == nil || len(result.Embeddings) == 0 {
		return nil, fmt.Errorf("no embedding data in response")
	}
	out := &types.EmbeddingResult{
		Embedding:        result.Embeddings[0],
		Usage:            result.Usage,
		Warnings:         result.Warnings,
		ProviderMetadata: result.ProviderMetadata,
	}
	if len(result.Responses) > 0 {
		out.Response = result.Responses[0]
	}
	return out, nil
}
