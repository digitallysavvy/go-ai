//go:build tsportred

package openai

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// The analogous Go unauthenticated wrapper path explicitly opts out of the default key loader.
func TestTSPortCodexTailCompatibleNoAPIKeyWrapperHeaders(t *testing.T) {
	// Exercise the HTTP request rather than a mocked constructor's headers.
	t.Setenv("OPENAI_API_KEY", "")
	var sent http.Header
	transport := tsportRoundTripper(func(req *http.Request) (*http.Response, error) {
		sent = req.Header.Clone()
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`))}, nil
	})
	p := New(Config{BaseURL: "https://api.example.com", Name: "test-provider", OpenAICompatible: true, NoAPIKey: true, Headers: map[string]string{"custom-header": "value"}, HTTPClient: &http.Client{Transport: transport}})
	model, err := p.ChatModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := model.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "test"}}); err != nil {
		t.Fatal(err)
	}
	if len(sent.Values("Authorization")) != 0 {
		t.Error("authorization header sent without an API key")
	}
	if !slices.Equal(sent.Values("Custom-Header"), []string{"value"}) {
		t.Error("custom header not forwarded")
	}
	wantUA := []string{version.ProviderUserAgent("openai-compatible") + " " + providerutils.RuntimeEnvironmentUserAgent()}
	if got := sent.Values("User-Agent"); !slices.Equal(got, wantUA) {
		t.Errorf("user-agent=%q, want %q", got, wantUA)
	}
}
