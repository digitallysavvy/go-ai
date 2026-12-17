package fireworks

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type urlRecorder struct{ urls []string }

func (r *urlRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.urls = append(r.urls, req.URL.String())
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: http.NoBody, Request: req}, nil
}

var asGivenPrompt = types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hi"}}}}}

const (
	asGivenSyncModel     = "accounts/fireworks/models/SSD-1B"
	asGivenWorkflowModel = "accounts/fireworks/models/flux-1-dev-fp8"
	asGivenAsyncModel    = "accounts/fireworks/models/flux-kontext-pro"
)

var asGivenCallPaths = map[string]bool{
	"/chat/completions": true, "/completions": true, "/embeddings": true,
	"/image_generation/" + asGivenSyncModel:                 true,
	"/workflows/" + asGivenWorkflowModel + "/text_to_image": true,
	"/workflows/" + asGivenAsyncModel:                       true,
}

// asGivenCalls runs every Together endpoint once; the responses are empty, so
// the calls fail after the request was sent, which is all that is recorded.
func asGivenCalls(p *Provider) map[string]func() {
	ctx := context.Background()
	return map[string]func(){
		"/chat/completions": func() {
			m, _ := p.LanguageModel("m")
			_, _ = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: asGivenPrompt})
		},
		"/completions": func() {
			m, _ := p.CompletionModel("m")
			_, _ = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: asGivenPrompt})
		},
		"/embeddings": func() {
			m, _ := p.EmbeddingModel("m")
			_, _ = m.DoEmbed(ctx, "x", nil)
		},
		"/image_generation/" + asGivenSyncModel: func() {
			m, _ := p.ImageModel(asGivenSyncModel)
			_, _ = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "x"})
		},
		"/workflows/" + asGivenWorkflowModel + "/text_to_image": func() {
			m, _ := p.ImageModel(asGivenWorkflowModel)
			_, _ = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "x"})
		},
		"/workflows/" + asGivenAsyncModel: func() {
			m, _ := p.ImageModel(asGivenAsyncModel)
			_, _ = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "x"})
		},
	}
}

// TS (ruling 19): the default base URL carries /v1, request paths do not, and
// a custom base URL is used as given (one trailing slash dropped).
func TestBaseURLIsUsedAsGiven(t *testing.T) {
	cases := []struct{ name, base, prefix string }{
		{"default", "", "https://api.fireworks.ai/inference/v1"},
		{"custom with a version", "https://proxy.test/proxy/v2", "https://proxy.test/proxy/v2"},
		{"trailing slash", "https://proxy.test/proxy/v2/", "https://proxy.test/proxy/v2"},
		{"host only", "https://proxy.test", "https://proxy.test"},
		{"already ending in v1", "https://proxy.test/v1", "https://proxy.test/v1"},
	}
	for _, c := range cases {
		for path := range asGivenCallPaths {
			t.Run(c.name+path, func(t *testing.T) {
				rec := &urlRecorder{}
				p := New(Config{APIKey: "k", BaseURL: c.base, HTTPClient: &http.Client{Transport: rec}})
				asGivenCalls(p)[path]()
				if len(rec.urls) == 0 || strings.SplitN(rec.urls[0], "?", 2)[0] != c.prefix+path {
					t.Fatalf("urls = %v, want %s%s", rec.urls, c.prefix, path)
				}
			})
		}
	}
}
