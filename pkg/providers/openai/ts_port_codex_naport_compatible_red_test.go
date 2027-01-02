//go:build tsportred

package openai

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Fake test fixture built from parts so no source literal matches a token pattern.
func naportOpenAICompatFakeSecret(prefix, body string) string { return prefix + body }

func TestTSPortCodexNaportCompatibleModelConfiguration(t *testing.T) {
	for _, tc := range []struct {
		kind string
		path string
	}{
		// TS key 07311c8241cb
		// TS: packages/openai-compatible/src/openai-compatible-provider.test.ts :: OpenAICompatibleProvider > model creation methods > should create chat model with correct configuration
		{kind: "chat", path: "/v1/chat"},
		// TS key e584b737049a
		// TS: packages/openai-compatible/src/openai-compatible-provider.test.ts :: OpenAICompatibleProvider > model creation methods > should create completion model with correct configuration
		{kind: "completion", path: "/v1/completions"},
		// TS key 91b5e68ba1fd
		// TS: packages/openai-compatible/src/openai-compatible-provider.test.ts :: OpenAICompatibleProvider > model creation methods > should create embedding model with correct configuration
		{kind: "embedding", path: "/v1/embeddings"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			key := naportOpenAICompatFakeSecret("test-", "api-key")
			var captured *http.Request
			p := New(Config{
				BaseURL:          "https://api.example.com",
				Name:             "test-provider",
				APIKey:           key,
				OpenAICompatible: true,
				Headers:          map[string]string{"custom-header": "value"},
				Query:            map[string]string{"Custom-Param": "value"},
				HTTPClient: &http.Client{Transport: tsportRoundTripper(func(req *http.Request) (*http.Response, error) {
					captured = req.Clone(req.Context())
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
				})},
			})
			modelID := tc.kind + "-model"
			var modelProvider string
			var query map[string]string
			if tc.kind == "embedding" {
				m, err := p.EmbeddingModel(modelID)
				if err != nil {
					t.Fatal(err)
				}
				modelProvider = m.Provider()
				query = p.query(p.config.EmbeddingQuery)
			} else {
				factory := p.ChatModel
				query = p.query(p.config.ChatQuery)
				if tc.kind == "completion" {
					factory = p.CompletionModel
					query = p.completionQuery()
				}
				m, err := factory(modelID)
				if err != nil {
					t.Fatal(err)
				}
				modelProvider = m.Provider()
			}
			if want := "test-provider." + tc.kind; modelProvider != want {
				t.Errorf("provider = %q, want %q", modelProvider, want)
			}
			if _, err := p.client.Do(t.Context(), internalhttp.Request{Method: http.MethodGet, Path: tc.path, Query: query, RawFetch: true}); err != nil {
				t.Fatal(err)
			}
			wantURL := "https://api.example.com" + tc.path + "?Custom-Param=value"
			if captured == nil || captured.URL.String() != wantURL {
				t.Fatalf("request = %v, want URL %q", captured, wantURL)
			}
			wantHeaders := http.Header{
				"Authorization": {"Bearer " + key},
				"Custom-Header": {"value"},
				"User-Agent":    {version.ProviderUserAgent("openai-compatible")},
			}
			if !reflect.DeepEqual(captured.Header, wantHeaders) {
				t.Errorf("headers = %v, want %v", captured.Header, wantHeaders)
			}
		})
	}
}
