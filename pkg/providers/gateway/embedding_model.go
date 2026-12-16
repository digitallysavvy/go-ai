package gateway

import (
	"context"
	"net/http"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// EmbeddingModel implements the provider.EmbeddingModel interface for AI Gateway
type EmbeddingModel struct {
	provider *Provider
	modelID  string
}

// NewEmbeddingModel creates a new AI Gateway embedding model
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
	return "gateway"
}

// ModelID returns the model ID
func (m *EmbeddingModel) ModelID() string {
	return m.modelID
}

// MaxEmbeddingsPerCall returns the maximum number of embeddings that can be generated in a single call
func (m *EmbeddingModel) MaxEmbeddingsPerCall() int {
	return 2048
}

// SupportsParallelCalls returns whether the model supports parallel embedding calls
func (m *EmbeddingModel) SupportsParallelCalls() bool {
	return true
}

// DoEmbed generates an embedding for a single input
func (m *EmbeddingModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	body := map[string]interface{}{
		"values": []string{input},
	}
	if opts != nil && opts.Dimensions != nil {
		body["dimensions"] = *opts.Dimensions
	}
	if opts != nil && opts.ProviderOptions != nil {
		if err := checkWireProviderOptions(opts.ProviderOptions); err != nil {
			return nil, err
		}
		body["providerOptions"] = gatewayWireProviderOptions(opts.ProviderOptions)
	}

	var callHeaders map[string]string
	if opts != nil {
		callHeaders = opts.Headers
	}
	headers := gatewayRequestHeaders(ctx, callHeaders, m.getModelConfigHeaders())

	var response gatewayEmbeddingResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator("gateway", providerutils.SchemaGatewayEmbedding),
		Method:           http.MethodPost,
		Path:             "/embedding-model",
		Body:             body,
		Headers:          headers,
	}, &response)
	if err != nil {
		return nil, m.handleErrorWithContext(ctx, err)
	}
	rawBody := rawJSONBody(httpResp.Body)
	result := &types.EmbeddingResult{
		Usage:            response.embeddingUsage(),
		Warnings:         warningsOrEmpty(response.Warnings),
		ProviderMetadata: response.ProviderMetadata,
		Response: types.EmbeddingResponse{
			Headers: flattenHeaders(httpResp.Headers),
			Body:    rawBody,
		},
	}
	if len(response.Embeddings) > 0 {
		result.Embedding = response.Embeddings[0]
	}

	return result, nil
}

// DoEmbedMany generates embeddings for multiple inputs
func (m *EmbeddingModel) DoEmbedMany(ctx context.Context, inputs []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	body := map[string]interface{}{
		"values": inputs,
	}
	if opts != nil && opts.Dimensions != nil {
		body["dimensions"] = *opts.Dimensions
	}
	if opts != nil && opts.ProviderOptions != nil {
		if err := checkWireProviderOptions(opts.ProviderOptions); err != nil {
			return nil, err
		}
		body["providerOptions"] = gatewayWireProviderOptions(opts.ProviderOptions)
	}

	var callHeaders map[string]string
	if opts != nil {
		callHeaders = opts.Headers
	}
	headers := gatewayRequestHeaders(ctx, callHeaders, m.getModelConfigHeaders())

	var response gatewayEmbeddingResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator("gateway", providerutils.SchemaGatewayEmbedding),
		Method:           http.MethodPost,
		Path:             "/embedding-model",
		Body:             body,
		Headers:          headers,
	}, &response)
	if err != nil {
		return nil, m.handleErrorWithContext(ctx, err)
	}
	result := &types.EmbeddingsResult{
		Embeddings:       response.Embeddings,
		Usage:            response.embeddingUsage(),
		Warnings:         warningsOrEmpty(response.Warnings),
		ProviderMetadata: response.ProviderMetadata,
		Responses:        []types.EmbeddingResponse{{Headers: flattenHeaders(httpResp.Headers), Body: rawJSONBody(httpResp.Body)}},
	}

	return result, nil
}

// getModelConfigHeaders returns headers specific to the gateway model configuration
func (m *EmbeddingModel) getModelConfigHeaders() map[string]string {
	return map[string]string{
		"ai-embedding-model-specification-version": "4",
		"ai-model-id": m.modelID,
	}
}

type gatewayEmbeddingResponse struct {
	Embeddings       [][]float64            `json:"embeddings"`
	Usage            *types.EmbeddingUsage  `json:"usage"`
	Warnings         []types.Warning        `json:"warnings,omitempty"`
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`
}

// embeddingUsage is TS `responseBody.usage ?? undefined`: Reported only when
// the response carried a usage object.
func (r gatewayEmbeddingResponse) embeddingUsage() types.EmbeddingUsage {
	if r.Usage == nil {
		return types.EmbeddingUsage{}
	}
	usage := *r.Usage
	usage.Reported = true
	return usage
}

// warningsOrEmpty is TS `responseBody.warnings ?? []` over the gateway
// warning schema (gatewayEmbeddingWarningSchema and its decision, image,
// reranking, speech, transcription and video twins): a discriminated union
// whose zod objects drop the keys another member uses, so an unsupported or
// compatibility warning keeps feature and details, a deprecated one setting
// and message, and an other one message.
func warningsOrEmpty(warnings []types.Warning) []types.Warning {
	out := make([]types.Warning, 0, len(warnings))
	for _, w := range warnings {
		switch w.Type {
		case "unsupported", "compatibility":
			out = append(out, types.Warning{Type: w.Type, Feature: w.Feature, Details: w.Details})
		case "deprecated":
			out = append(out, types.Warning{Type: w.Type, Setting: w.Setting, Message: w.Message})
		case "other":
			out = append(out, types.Warning{Type: w.Type, Message: w.Message})
		default:
			out = append(out, w)
		}
	}
	return out
}

func rawJSONBody(body []byte) interface{} {
	var raw interface{}
	if err := jsonexact.Unmarshal(body, &raw); err != nil {
		return nil
	}
	return raw
}

// handleError converts errors to appropriate provider errors
func (m *EmbeddingModel) handleError(err error) error {
	return m.handleErrorWithContext(context.Background(), err)
}

func (m *EmbeddingModel) handleErrorWithContext(ctx context.Context, err error) error {
	// Use the same error handling as language model
	lm := &LanguageModel{provider: m.provider, modelID: m.modelID}
	return lm.handleErrorWithContext(ctx, err)
}
