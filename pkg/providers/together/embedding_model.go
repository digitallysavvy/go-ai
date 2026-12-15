package together

import (
	"context"
	"net/http"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// EmbeddingModel implements the provider.EmbeddingModel interface for Together AI
type EmbeddingModel struct {
	provider *Provider
	modelID  string
}

// NewEmbeddingModel creates a new Together AI embedding model
func NewEmbeddingModel(provider *Provider, modelID string) *EmbeddingModel {
	return &EmbeddingModel{
		provider: provider,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *EmbeddingModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *EmbeddingModel) Provider() string {
	return "togetherai.embedding"
}

// ModelID returns the model ID
func (m *EmbeddingModel) ModelID() string {
	return m.modelID
}

// MaxEmbeddingsPerCall returns the maximum number of embeddings per call
// Together AI supports 2048 embeddings per API call
func (m *EmbeddingModel) MaxEmbeddingsPerCall() int {
	return 2048
}

// SupportsParallelCalls returns whether parallel calls are supported
func (m *EmbeddingModel) SupportsParallelCalls() bool {
	return true
}

// DoEmbed performs embedding for a single input
func (m *EmbeddingModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	result, err := m.DoEmbedMany(ctx, []string{input}, opts)
	if err != nil {
		return nil, err
	}
	if len(result.Embeddings) == 0 {
		// TS embed() rejects a response without embeddings with
		// InvalidResponseDataError("No embedding generated.", data: []).
		return nil, providererrors.NewInvalidResponseDataError([][]float64{}, "No embedding generated.")
	}
	embedding := result.Embeddings[0]
	r := &types.EmbeddingResult{
		Embedding:        embedding,
		Usage:            result.Usage,
		Warnings:         result.Warnings,
		ProviderMetadata: result.ProviderMetadata,
	}
	if len(result.Responses) > 0 {
		r.Response = result.Responses[0]
	}
	return r, nil
}

// DoEmbedMany performs embedding for multiple inputs in a batch
func (m *EmbeddingModel) DoEmbedMany(ctx context.Context, inputs []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("togetherai", opts.ProviderOptions["togetherai"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("together", opts.ProviderOptions["together"]); err != nil {
			return nil, err
		}
	}
	// TS OpenAICompatibleEmbeddingModel parses provider options before the
	// too-many-values check.
	if opts != nil {
		if err := providerutils.ValidateOpenAICompatibleEmbeddingOptions(opts.ProviderOptions, "togetherai"); err != nil {
			return nil, err
		}
	}
	if len(inputs) > m.MaxEmbeddingsPerCall() {
		return nil, &providererrors.TooManyEmbeddingValuesForCallError{
			Provider:             m.Provider(),
			ModelID:              m.modelID,
			MaxEmbeddingsPerCall: m.MaxEmbeddingsPerCall(),
			Values:               inputs,
		}
	}
	reqBody := map[string]interface{}{
		"input": inputs,
		"model": m.modelID,
		// TS OpenAICompatibleEmbeddingModel always sends encoding_format.
		"encoding_format": "float",
	}
	warnings := applyEmbeddingDimensions(reqBody, opts)
	var response togetherEmbedResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaCompatEmbedding),
		Method:           http.MethodPost,
		Path:             "/v1/embeddings",
		Body:             reqBody,
		Headers:          optsHeaders(opts),
	}, &response)
	if err != nil {
		if cause, ok := internalhttp.FetchRejectionCause(err); ok {
			return nil, cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
		}
		if noResp, ok := internalhttp.NoResponseError(err); ok {
			return nil, noResp // TS handleFetchError: an abort or timeout is returned unchanged
		}
		if pe, ok := providerutils.OpenAICompatibleAPIError("together", err); ok {
			return nil, pe // TS openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure
		}
		// TS handleFetchError: a failure without an HTTP response (abort, deadline, the "Cannot connect to API" error) is returned unchanged
		return nil, err
	}
	embeddings := make([][]float64, len(response.Data))
	for i, item := range response.Data {
		embeddings[i] = item.Embedding
	}
	result := &types.EmbeddingsResult{
		Embeddings: embeddings,
		Warnings:   warnings,
		Usage:      response.embeddingUsage(),
		Responses:  []types.EmbeddingResponse{{Headers: providerutils.ExtractHeaders(httpResp.Headers), Body: providerutils.RawJSONBody(httpResp.Body)}},
	}
	if len(response.ProviderMetadata) > 0 {
		result.ProviderMetadata = map[string]interface{}{}
		for k, v := range response.ProviderMetadata {
			result.ProviderMetadata[k] = v
		}
	}
	return result, nil
}

// optsHeaders extracts the Headers map from EmbedModelOptions (nil-safe).
func optsHeaders(opts *provider.EmbedModelOptions) map[string]string {
	if opts == nil {
		return nil
	}
	return opts.Headers
}

type togetherEmbedResponse struct {
	Object string `json:"object"`
	Data   []struct {
		Object    string    `json:"object"`
		Embedding []float64 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
	Model string `json:"model"`
	Usage *struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
	// ProviderMetadata is passed through like TS OpenAICompatibleEmbeddingModel.
	ProviderMetadata map[string]map[string]interface{} `json:"providerMetadata"`
}

// embeddingUsage maps the wire usage as TS `response.usage ? { tokens:
// response.usage.prompt_tokens } : undefined`: Reported only when the
// response carried a usage object.
func (r togetherEmbedResponse) embeddingUsage() types.EmbeddingUsage {
	if r.Usage == nil {
		return types.EmbeddingUsage{}
	}
	return types.EmbeddingUsage{
		Tokens:      float64(r.Usage.PromptTokens),
		InputTokens: r.Usage.PromptTokens,
		TotalTokens: r.Usage.TotalTokens,
		Reported:    true,
	}
}

// applyEmbeddingDimensions sets the request's dimensions: the provider option
// wins over the top-level dimensions setting (TS #22338).
func applyEmbeddingDimensions(reqBody map[string]interface{}, opts *provider.EmbedModelOptions) []types.Warning {
	if opts == nil {
		return nil
	}
	resolved, warnings := providerutils.ResolveOpenAICompatibleProviderOptions("together", opts.ProviderOptions)
	// TS provider id togetherai.embedding: its options live under "togetherai".
	mergeTogetherAIProviderOptions(resolved, opts.ProviderOptions)
	if d, ok := providerutils.ResolveEmbeddingDimensions(resolved["dimensions"], opts.Dimensions); ok {
		reqBody["dimensions"] = d
	}
	// providerOptions.<provider>.user (TS openaiCompatibleEmbeddingModelOptions.user).
	// An empty string is kept (JSON.stringify keeps user: '').
	if u, ok := resolved["user"].(string); ok {
		reqBody["user"] = u
	}
	return warnings
}
