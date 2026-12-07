package providerutils

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// EmbedSingle adapts a batch-capable provider.EmbeddingModel's DoEmbedMany for
// a single-input DoEmbed call. When the provider returns a 2xx response with no
// embeddings, it returns TS embed()'s InvalidResponseDataError instead of
// panicking on Embeddings[0], and forwards Usage, Warnings, ProviderMetadata,
// and the first Response entry.
func EmbedSingle(ctx context.Context, m provider.EmbeddingModel, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	result, err := m.DoEmbedMany(ctx, []string{input}, opts)
	if err != nil {
		return nil, err
	}
	if result == nil || len(result.Embeddings) == 0 {
		return nil, providererrors.NewInvalidResponseDataError([][]float64{}, "No embedding generated.")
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
