package azure

import (
	"context"
	"net/http"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// EmbeddingModel implements the provider.EmbeddingModel interface for Azure OpenAI
type EmbeddingModel struct {
	provider     *Provider
	deploymentID string
}

// NewEmbeddingModel creates a new Azure OpenAI embedding model
func NewEmbeddingModel(provider *Provider, deploymentID string) *EmbeddingModel {
	return &EmbeddingModel{
		provider:     provider,
		deploymentID: deploymentID,
	}
}

// SpecificationVersion returns the specification version
func (m *EmbeddingModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *EmbeddingModel) Provider() string {
	return "azure.embeddings"
}

// ModelID returns the deployment ID
func (m *EmbeddingModel) ModelID() string {
	return m.deploymentID
}

// MaxEmbeddingsPerCall returns the maximum number of embeddings per call
// Azure OpenAI supports 2048 embeddings per API call
func (m *EmbeddingModel) MaxEmbeddingsPerCall() int {
	return 2048
}

// MaxInputBytesPerCall returns the conservative UTF-8 input byte budget for a
// single embeddings request. ai.EmbedMany uses it to split large requests.
// Mirrors the TS SDK's EXPERIMENTAL_EMBEDDING_MODEL_MAX_INPUT_BYTES_PER_CALL = 300_000.
func (m *EmbeddingModel) MaxInputBytesPerCall() int {
	return 300_000
}

// SupportsParallelCalls returns whether parallel calls are supported
func (m *EmbeddingModel) SupportsParallelCalls() bool {
	return true
}

// DoEmbed performs embedding for a single input. TS has only
// doEmbed({values}), so this is a one-value batch (array input on the wire).
func (m *EmbeddingModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	many, err := m.DoEmbedMany(ctx, []string{input}, opts)
	if err != nil {
		return nil, err
	}
	if len(many.Embeddings) == 0 {
		// TS embed() rejects a response without embeddings with
		// InvalidResponseDataError("No embedding generated.", data: []).
		return nil, providererrors.NewInvalidResponseDataError([][]float64{}, "No embedding generated.")
	}
	embedding := many.Embeddings[0]
	result := &types.EmbeddingResult{Embedding: embedding, Usage: many.Usage, Warnings: many.Warnings}
	if len(many.Responses) > 0 {
		result.Response = many.Responses[0]
	}
	return result, nil
}

// azureEmbeddingOptionsSchema is openaiEmbeddingModelOptions (Azure reuses
// OpenAIEmbeddingModel, which parses providerOptions.openai).
var azureEmbeddingOptionsSchema = providerutils.OptionSchema{
	"dimensions": providerutils.OptNumber,
	"user":       providerutils.OptString,
}

// DoEmbedMany performs embedding for multiple inputs in a batch
func (m *EmbeddingModel) DoEmbedMany(ctx context.Context, inputs []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("azure", opts.ProviderOptions["azure"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("openai", opts.ProviderOptions["openai"]); err != nil {
			return nil, err
		}
	}
	if len(inputs) > m.MaxEmbeddingsPerCall() {
		return nil, &providererrors.TooManyEmbeddingValuesForCallError{
			Provider:             m.Provider(),
			ModelID:              m.deploymentID,
			MaxEmbeddingsPerCall: m.MaxEmbeddingsPerCall(),
			Values:               inputs,
		}
	}
	if opts != nil {
		if err := providerutils.ValidateMapProviderOptions("openai", opts.ProviderOptions, azureEmbeddingOptionsSchema); err != nil {
			return nil, err
		}
	}
	reqBody := map[string]interface{}{
		"input":           inputs,
		"model":           m.deploymentID,
		"encoding_format": "float",
	}
	applyEmbeddingDimensions(reqBody, opts)
	path := m.provider.endpointPath(m.deploymentID, "/embeddings")
	headers, err := m.provider.requestHeaders(ctx, optsHeaders(opts))
	if err != nil {
		return nil, m.handleError(err)
	}

	var response azureEmbeddingResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaOpenAIEmbedding),
		Method:           http.MethodPost,
		Path:             path,
		Body:             reqBody,
		Headers:          headers,
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}

	embeddings := make([][]float64, len(response.Data))
	for i, data := range response.Data {
		embeddings[i] = data.Embedding
	}

	return &types.EmbeddingsResult{
		Embeddings: embeddings,
		Usage:      response.embeddingUsage(),
		Responses:  []types.EmbeddingResponse{{Headers: providerutils.ExtractHeaders(httpResp.Headers), Body: providerutils.RawJSONBody(httpResp.Body)}},
	}, nil
}

// handleError converts errors to provider errors
func (m *EmbeddingModel) handleError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	if providererrors.IsLoadAPIKeyError(err) {
		return err // TS throws LoadAPIKeyError unwrapped
	}
	if pe, ok := providerutils.OpenAICompatibleAPIError(m.Provider(), err); ok {
		return pe // TS openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure
	}
	return providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
}

// optsHeaders extracts the Headers map from EmbedModelOptions (nil-safe).
func optsHeaders(opts *provider.EmbedModelOptions) map[string]string {
	if opts == nil {
		return nil
	}
	return opts.Headers
}

// azureEmbeddingResponse represents the Azure OpenAI embeddings API response
type azureEmbeddingResponse struct {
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
}

// embeddingUsage maps the wire usage as TS `response.usage ? { tokens:
// response.usage.prompt_tokens } : undefined`: Reported only when the
// response carried a usage object.
func (r azureEmbeddingResponse) embeddingUsage() types.EmbeddingUsage {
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

// applyEmbeddingDimensions sets the request's dimensions:
// providerOptions.openai.dimensions wins over the top-level dimensions
// setting (TS #22338; Azure embeddings use the OpenAI options namespace).
func applyEmbeddingDimensions(reqBody map[string]interface{}, opts *provider.EmbedModelOptions) {
	if opts == nil {
		return
	}
	// Read through the JSON form so a Go-typed literal (map[string]int,
	// map[string]string) is read like the map form.
	openaiOpts, _ := providerutils.NormalizeProviderOptionsObject(opts.ProviderOptions["openai"])
	if d, ok := providerutils.ResolveEmbeddingDimensions(openaiOpts["dimensions"], opts.Dimensions); ok {
		reqBody["dimensions"] = d
	}
	// providerOptions.openai.user (TS openaiEmbeddingModelOptions.user).
	if u, ok := openaiOpts["user"].(string); ok {
		reqBody["user"] = u
	}
}
