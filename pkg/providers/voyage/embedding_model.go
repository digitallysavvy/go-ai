package voyage

import (
	"bytes"
	"context"
	"net/http"
	"sort"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type EmbeddingModel struct {
	provider *Provider
	modelID  string
}

func NewEmbeddingModel(provider *Provider, modelID string) *EmbeddingModel {
	return &EmbeddingModel{provider: provider, modelID: modelID}
}

func (m *EmbeddingModel) SpecificationVersion() string { return "v4" }
func (m *EmbeddingModel) Provider() string             { return "voyage.embedding" }
func (m *EmbeddingModel) ModelID() string              { return m.modelID }
func (m *EmbeddingModel) MaxEmbeddingsPerCall() int    { return 128 }
func (m *EmbeddingModel) SupportsParallelCalls() bool  { return true }

func (m *EmbeddingModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	out, err := m.DoEmbedMany(ctx, []string{input}, opts)
	if err != nil {
		return nil, err
	}
	if len(out.Embeddings) == 0 {
		// TS embed() rejects a response without embeddings with
		// InvalidResponseDataError("No embedding generated.", data: []).
		return nil, providererrors.NewInvalidResponseDataError([][]float64{}, "No embedding generated.")
	}
	embedding := out.Embeddings[0]
	res := &types.EmbeddingResult{Embedding: embedding, Usage: out.Usage, Warnings: out.Warnings}
	if len(out.Responses) > 0 {
		res.Response = out.Responses[0]
	}
	return res, nil
}

func (m *EmbeddingModel) DoEmbedMany(ctx context.Context, inputs []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	// TS VoyageEmbeddingModel parses provider options before the count check.
	if opts != nil {
		if err := validateEmbeddingProviderOptions(opts.ProviderOptions); err != nil {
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

	reqBody := map[string]interface{}{"input": inputs, "model": m.modelID}
	if voyageOpts := voyageProviderOptions(opts); voyageOpts != nil {
		if v, ok := voyageOpts["inputType"]; ok {
			reqBody["input_type"] = v
		}
		if v, ok := voyageOpts["truncation"]; ok {
			reqBody["truncation"] = v
		}
		if v, ok := voyageOpts["outputDimension"]; ok {
			reqBody["output_dimension"] = v
		}
		if v, ok := voyageOpts["outputDtype"]; ok {
			reqBody["output_dtype"] = v
		}
	}

	// Top-level dimensions (TS #22338); providerOptions.voyage.outputDimension wins.
	if _, ok := reqBody["output_dimension"]; !ok && opts != nil && opts.Dimensions != nil {
		reqBody["output_dimension"] = *opts.Dimensions
	}

	var response struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
			// z.number(): an index or token count may be fractional.
			Index float64 `json:"index"`
		} `json:"data"`
		Usage *struct {
			TotalTokens float64 `json:"total_tokens"`
		} `json:"usage,omitempty"`
	}
	orderedBody, err := providerutils.StringifyOrderedErr(reqBody, map[string][]string{
		"": {"input", "model", "input_type", "truncation", "output_dimension", "output_dtype"},
	})
	if err != nil {
		return nil, err
	}
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaVoyageEmbedding),
		Method:           http.MethodPost,
		Path:             "/embeddings",
		// TS JSON.stringify({input, model, input_type, truncation,
		// output_dimension, output_dtype}): that key order, not sorted keys.
		Body:    bytes.NewBufferString(orderedBody),
		Headers: optsHeaders(opts),
	}, &response)
	if err != nil {
		return nil, handleError(err)
	}
	// JS Array.prototype.sort is stable.
	sort.SliceStable(response.Data, func(i, j int) bool { return response.Data[i].Index < response.Data[j].Index })
	embeddings := make([][]float64, 0, len(response.Data))
	for _, item := range response.Data {
		embeddings = append(embeddings, item.Embedding)
	}
	var tokens float64
	if response.Usage != nil {
		tokens = response.Usage.TotalTokens
	}
	return &types.EmbeddingsResult{
		Embeddings: embeddings,
		// TS always returns `usage: { tokens: response.usage?.total_tokens ?? 0 }`.
		Usage:     types.EmbeddingUsage{Tokens: tokens, InputTokens: int(tokens), TotalTokens: int(tokens), Reported: true},
		Responses: []types.EmbeddingResponse{{Headers: providerutils.ExtractHeaders(httpResp.Headers), Body: providerutils.RawJSONBody(httpResp.Body)}},
	}, nil
}

func voyageProviderOptions(opts *provider.EmbedModelOptions) map[string]interface{} {
	if opts == nil || opts.ProviderOptions == nil {
		return nil
	}
	// Go-typed literals read like their JSON form (OVC-01).
	raw, ok := providerutils.NormalizeOptionsJSON(opts.ProviderOptions)["voyage"]
	if !ok {
		return nil
	}
	asMap, ok := raw.(map[string]interface{})
	if !ok {
		return nil
	}
	return asMap
}
