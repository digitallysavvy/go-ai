package middleware

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// EmbeddingModelMiddleware defines middleware that can be applied to embedding models
// to transform parameters and wrap embedding operations.
type EmbeddingModelMiddleware struct {
	// SpecificationVersion documents the middleware's expected provider spec version.
	SpecificationVersion string

	// OverrideProvider allows overriding the provider name
	OverrideProvider func(model provider.EmbeddingModel) string

	// OverrideModelID allows overriding the model ID
	OverrideModelID func(model provider.EmbeddingModel) string

	// OverrideMaxEmbeddingsPerCall allows overriding the maximum batch size.
	OverrideMaxEmbeddingsPerCall func(model provider.EmbeddingModel) int

	// OverrideSupportsParallelCalls allows overriding parallel-call support.
	OverrideSupportsParallelCalls func(model provider.EmbeddingModel) bool

	// TransformParams transforms the call options (headers, provider options)
	// before they are passed to the embedding model, as in the language model
	// and image model middleware. With several middlewares the first one's
	// output is the second one's input. A nil call-options pointer reaches it
	// as empty options, never nil. It runs before TransformInput, for both
	// DoEmbed and DoEmbedMany; the call context carries cancellation (the TS
	// abort signal).
	TransformParams func(ctx context.Context, params *provider.EmbedModelOptions, model provider.EmbeddingModel) (*provider.EmbedModelOptions, error)

	// TransformInput transforms the input before it is passed to the embedding model
	TransformInput func(ctx context.Context, input string, model provider.EmbeddingModel) (string, error)

	// WrapEmbed wraps the embed operation of the embedding model
	WrapEmbed func(ctx context.Context, doEmbed func() (*types.EmbeddingResult, error), input string, model provider.EmbeddingModel) (*types.EmbeddingResult, error)

	// WrapEmbedMany wraps the batch embed operation of the embedding model
	WrapEmbedMany func(ctx context.Context, doEmbedMany func() (*types.EmbeddingsResult, error), inputs []string, model provider.EmbeddingModel) (*types.EmbeddingsResult, error)
}

// wrappedEmbeddingModel wraps an EmbeddingModel with middleware
type wrappedEmbeddingModel struct {
	model      provider.EmbeddingModel
	middleware *EmbeddingModelMiddleware
	modelID    *string
	providerID *string
}

// WrapEmbeddingModel wraps an EmbeddingModel instance with middleware functionality.
// This function allows you to apply middleware to transform parameters and wrap
// embed operations of an embedding model.
//
// When multiple middlewares are provided, the first middleware will transform
// the input first, and the last middleware will be wrapped directly around the model.
func WrapEmbeddingModel(model provider.EmbeddingModel, middleware []*EmbeddingModelMiddleware, modelID, providerID *string) provider.EmbeddingModel {
	if len(middleware) == 0 {
		return model
	}

	// Apply middleware in reverse order (last middleware wraps directly around model)
	wrappedModel := model
	for i := len(middleware) - 1; i >= 0; i-- {
		wrappedModel = doWrapEmbeddingModel(wrappedModel, middleware[i], modelID, providerID)
	}
	return wrappedModel
}

func doWrapEmbeddingModel(model provider.EmbeddingModel, middleware *EmbeddingModelMiddleware, modelID, providerID *string) provider.EmbeddingModel {
	return &wrappedEmbeddingModel{
		model:      model,
		middleware: middleware,
		modelID:    modelID,
		providerID: providerID,
	}
}

// SpecificationVersion returns the specification version
func (w *wrappedEmbeddingModel) SpecificationVersion() string {
	return w.model.SpecificationVersion()
}

// Provider returns the provider name
func (w *wrappedEmbeddingModel) Provider() string {
	if w.providerID != nil {
		return *w.providerID
	}
	if w.middleware.OverrideProvider != nil {
		return w.middleware.OverrideProvider(w.model)
	}
	return w.model.Provider()
}

// ModelID returns the model ID
func (w *wrappedEmbeddingModel) ModelID() string {
	if w.modelID != nil {
		return *w.modelID
	}
	if w.middleware.OverrideModelID != nil {
		return w.middleware.OverrideModelID(w.model)
	}
	return w.model.ModelID()
}

// MaxEmbeddingsPerCall returns the maximum number of embeddings per call
func (w *wrappedEmbeddingModel) MaxEmbeddingsPerCall() int {
	if w.middleware.OverrideMaxEmbeddingsPerCall != nil {
		return w.middleware.OverrideMaxEmbeddingsPerCall(w.model)
	}
	return w.model.MaxEmbeddingsPerCall()
}

// SupportsParallelCalls returns whether parallel calls are supported
func (w *wrappedEmbeddingModel) SupportsParallelCalls() bool {
	if w.middleware.OverrideSupportsParallelCalls != nil {
		return w.middleware.OverrideSupportsParallelCalls(w.model)
	}
	return w.model.SupportsParallelCalls()
}

// transformParams applies the middleware's TransformParams (if any) to the
// call options.
func (w *wrappedEmbeddingModel) transformParams(ctx context.Context, opts *provider.EmbedModelOptions) (*provider.EmbedModelOptions, error) {
	if w.middleware.TransformParams == nil {
		return opts, nil
	}
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	return w.middleware.TransformParams(ctx, opts, w.model)
}

// DoEmbed performs embedding for a single input
func (w *wrappedEmbeddingModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	opts, err := w.transformParams(ctx, opts)
	if err != nil {
		return nil, err
	}
	// Transform input if middleware provides transformInput
	transformedInput := input
	if w.middleware.TransformInput != nil {
		var err error
		transformedInput, err = w.middleware.TransformInput(ctx, input, w.model)
		if err != nil {
			return nil, err
		}
	}

	// Create the doEmbed function
	doEmbed := func() (*types.EmbeddingResult, error) {
		return w.model.DoEmbed(ctx, transformedInput, opts)
	}

	// Wrap embed if middleware provides wrapEmbed
	if w.middleware.WrapEmbed != nil {
		return w.middleware.WrapEmbed(ctx, doEmbed, transformedInput, w.model)
	}

	return doEmbed()
}

// DoEmbedMany performs embedding for multiple inputs in a batch
func (w *wrappedEmbeddingModel) DoEmbedMany(ctx context.Context, inputs []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	opts, err := w.transformParams(ctx, opts)
	if err != nil {
		return nil, err
	}
	transformedInputs := inputs
	if w.middleware.TransformInput != nil {
		transformedInputs = make([]string, len(inputs))
		for i, input := range inputs {
			transformed, err := w.middleware.TransformInput(ctx, input, w.model)
			if err != nil {
				return nil, err
			}
			transformedInputs[i] = transformed
		}
	}

	// Create the doEmbedMany function
	doEmbedMany := func() (*types.EmbeddingsResult, error) {
		return w.model.DoEmbedMany(ctx, transformedInputs, opts)
	}

	// Wrap embed many if middleware provides wrapEmbedMany
	if w.middleware.WrapEmbedMany != nil {
		return w.middleware.WrapEmbedMany(ctx, doEmbedMany, transformedInputs, w.model)
	}

	return doEmbedMany()
}

// MaxInputBytesPerCall forwards the wrapped model's experimental UTF-8 input
// byte budget (see provider.EmbeddingModelMaxInputBytesPerCall). Returns 0
// (no limit) when the wrapped model does not expose one.
func (w *wrappedEmbeddingModel) MaxInputBytesPerCall() int {
	if m, ok := w.model.(provider.EmbeddingModelMaxInputBytesPerCall); ok {
		return m.MaxInputBytesPerCall()
	}
	return 0
}

// TransformEmbeddingProviderOptions forwards the wrapped model's experimental
// provider-options transformer (see provider.EmbeddingModelProviderOptionsTransformer).
// Returns the options unchanged when the wrapped model does not expose one.
func (w *wrappedEmbeddingModel) TransformEmbeddingProviderOptions(ctx context.Context, input provider.EmbeddingProviderOptionsTransformInput) (map[string]interface{}, error) {
	if t, ok := w.model.(provider.EmbeddingModelProviderOptionsTransformer); ok {
		return t.TransformEmbeddingProviderOptions(ctx, input)
	}
	return input.ProviderOptions, nil
}
