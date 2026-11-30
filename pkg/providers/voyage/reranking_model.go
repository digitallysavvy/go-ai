package voyage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

type RerankingModel struct {
	provider *Provider
	modelID  string
}

func NewRerankingModel(provider *Provider, modelID string) *RerankingModel {
	return &RerankingModel{provider: provider, modelID: modelID}
}

func (m *RerankingModel) SpecificationVersion() string { return "v4" }
func (m *RerankingModel) Provider() string             { return "voyage.reranking" }
func (m *RerankingModel) ModelID() string              { return m.modelID }

func (m *RerankingModel) DoRerank(ctx context.Context, opts *provider.RerankOptions) (*types.RerankResult, error) {
	if opts == nil {
		return nil, fmt.Errorf("rerank options cannot be nil")
	}
	if err := validateRerankProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	docs, warnings := toVoyageDocuments(opts.Documents)
	reqBody := map[string]interface{}{
		"query":     opts.Query,
		"documents": docs,
		"model":     m.modelID,
	}
	if opts.TopN != nil {
		reqBody["top_k"] = *opts.TopN
	}
	// Go-typed literals read like their JSON form (OVC-01).
	if po, ok := providerutils.NormalizeOptionsJSON(opts.ProviderOptions)["voyage"].(map[string]interface{}); ok {
		if v, ok := po["returnDocuments"]; ok {
			reqBody["return_documents"] = v
		}
		if v, ok := po["truncation"]; ok {
			reqBody["truncation"] = v
		}
	}

	var response struct {
		Data []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
		} `json:"data"`
	}
	orderedBody, err := providerutils.StringifyOrderedErr(reqBody, map[string][]string{
		"": {"query", "documents", "model", "top_k", "return_documents", "truncation"},
	})
	if err != nil {
		return nil, err
	}
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaVoyageRerank),
		Method:           http.MethodPost,
		Path:             "/rerank",
		// TS JSON.stringify({query, documents, model, top_k, return_documents,
		// truncation}): that key order, not sorted keys.
		Body:    bytes.NewBufferString(orderedBody),
		Headers: opts.Headers,
	}, &response)
	if err != nil {
		return nil, handleError(err)
	}

	ranking := make([]types.RerankItem, 0, len(response.Data))
	for _, item := range response.Data {
		ranking = append(ranking, types.RerankItem{Index: item.Index, RelevanceScore: item.RelevanceScore})
	}
	return &types.RerankResult{
		Ranking:  ranking,
		Warnings: warnings,
		Response: types.RerankResponse{
			Timestamp: time.Now(),
			ModelID:   m.modelID,
			Headers:   map[string][]string(httpResp.Headers),
			Body:      providerutils.RawJSONBody(httpResp.Body),
		},
	}, nil
}

func toVoyageDocuments(docs interface{}) ([]string, []types.Warning) {
	switch v := docs.(type) {
	case []string:
		return v, nil
	case []map[string]interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, stringifyDocument(item))
		}
		return out, []types.Warning{{
			Type:    "compatibility",
			Feature: "object documents",
			Details: "Object documents are converted to strings.",
		}}
	case []interface{}:
		out := make([]string, 0, len(v))
		objects := false
		for _, item := range v {
			if str, ok := item.(string); ok {
				out = append(out, str)
				continue
			}
			objects = true
			out = append(out, stringifyDocument(item))
		}
		if !objects {
			return out, nil
		}
		return out, []types.Warning{{
			Type:    "compatibility",
			Feature: "object documents",
			Details: "Object documents are converted to strings.",
		}}
	case []json.RawMessage:
		items := make([]interface{}, len(v))
		for i, item := range v {
			items[i] = item
		}
		return toVoyageDocuments(items)
	default:
		return []string{}, nil
	}
}

// stringifyDocument is JSON.stringify(document) for an object document: raw
// JSON keeps its key order, HTML characters stay literal. A Go map has no
// order, so its keys are sorted.
func stringifyDocument(doc interface{}) string {
	if raw, ok := providerutils.RawJSONObject(doc); ok {
		if parsed, ok := jsonorder.Parse(raw); ok {
			return jsonorder.Stringify(parsed)
		}
	}
	b, err := jsonstr.Marshal(doc)
	if err != nil {
		return "null"
	}
	return string(b)
}
