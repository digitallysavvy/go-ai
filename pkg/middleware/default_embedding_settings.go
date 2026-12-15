package middleware

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// DefaultEmbeddingSettingsMiddleware creates an embedding model middleware
// that applies default call settings to every DoEmbed and DoEmbedMany call.
// Like the TypeScript defaultEmbeddingSettingsMiddleware, only Headers and
// ProviderOptions are defaults (other fields of settings, such as Dimensions,
// are ignored). Headers are merged per key and ProviderOptions are deep
// merged, the call winning on every collision, with the same merge helpers
// DefaultSettingsMiddleware uses. When neither side sets a map, it stays
// unset. The merge never writes into settings or into the call's options;
// nested provider option objects are shared, read-only, with both inputs.
func DefaultEmbeddingSettingsMiddleware(settings *provider.EmbedModelOptions) *EmbeddingModelMiddleware {
	return &EmbeddingModelMiddleware{
		SpecificationVersion: "v4",
		TransformParams: func(_ context.Context, params *provider.EmbedModelOptions, _ provider.EmbeddingModel) (*provider.EmbedModelOptions, error) {
			if settings == nil {
				return params, nil
			}
			var call provider.EmbedModelOptions
			if params != nil {
				call = *params
			}
			if err := checkProviderOptionsMergeable(settings.ProviderOptions, call.ProviderOptions); err != nil {
				return nil, err
			}
			result := call
			result.Headers = mergeHeaders(settings.Headers, call.Headers)
			result.ProviderOptions = deepMergeProviderOptions(settings.ProviderOptions, call.ProviderOptions)
			// a map taken whole from either side is copied: the result is
			// handed to one call and must not alias the shared settings or
			// the caller's own map
			if sameMap(result.ProviderOptions, settings.ProviderOptions) || sameMap(result.ProviderOptions, call.ProviderOptions) {
				result.ProviderOptions = copyAnyMap(result.ProviderOptions)
			}
			return &result, nil
		},
	}
}
