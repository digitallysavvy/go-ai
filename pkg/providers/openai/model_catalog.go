package openai

import (
	"context"
	"fmt"
	"net/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/modelcatalog"
)

const OpenAIModelsEndpoint = "https://api.openai.com/v1/models"

// ModelCatalogRefresher fetches OpenAI model IDs from the public models API.
type ModelCatalogRefresher struct {
	APIKey     string
	HTTPClient *http.Client
	Endpoint   string
}

// Fetch retrieves OpenAI model IDs for maintainer-triggered model_ids.go refreshes.
func (r ModelCatalogRefresher) Fetch(ctx context.Context) ([]modelcatalog.ModelID, error) {
	if r.APIKey == "" {
		return nil, fmt.Errorf("openai API key is required")
	}
	endpoint := r.Endpoint
	if endpoint == "" {
		endpoint = OpenAIModelsEndpoint
	}
	client := r.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.APIKey)

	resp, err := internalhttp.WithFetchRedirects(client).Do(req)
	if err != nil {
		return nil, internalhttp.TransportErrorCtx(req.Context(), err) // TS handleFetchError
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("openai models request failed: %s", resp.Status)
	}

	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	// Bounded like every other response body (the shared 2 GiB limit).
	raw, err := fileutil.ReadResponseWithSizeLimit(resp, req.URL.String(), fileutil.DefaultMaxDownloadSize)
	if err != nil {
		return nil, err
	}
	if err := jsonexact.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	models := make([]modelcatalog.ModelID, 0, len(body.Data))
	for _, item := range body.Data {
		if item.ID == "" {
			continue
		}
		models = append(models, modelcatalog.ModelID{ID: item.ID})
	}
	return models, nil
}
