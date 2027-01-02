package openai

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

type uaRoundTripper func(*http.Request) (*http.Response, error)

func (f uaRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func sentUserAgent(t *testing.T, cfg Config) []string {
	t.Helper()
	var sent http.Header
	cfg.HTTPClient = &http.Client{Transport: uaRoundTripper(func(req *http.Request) (*http.Response, error) {
		sent = req.Header.Clone()
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`))}, nil
	})}
	model, err := New(cfg).ChatModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := model.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "test"}}); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ua := range sent.Values("User-Agent") {
		// The HTTP layer appends " go/<toolchain>"; only the SDK token is under test.
		out = append(out, strings.Join(strings.Fields(ua)[:len(strings.Fields(ua))-1], " "))
	}
	return out
}

// TS openai-compatible-provider.ts getHeaders appends
// `ai-sdk-openai-compatible/<version>`.
func TestOpenAICompatibleDefaultUserAgent(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	got := sentUserAgent(t, Config{BaseURL: "https://api.example.com", Name: "test-provider", OpenAICompatible: true, NoAPIKey: true})
	if want := []string{version.ProviderUserAgent("openai-compatible")}; !slices.Equal(got, want) {
		t.Errorf("user-agent=%q, want %q", got, want)
	}
}

func TestOpenAICompatibleUserAgentOverrides(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	got := sentUserAgent(t, Config{BaseURL: "https://api.example.com", OpenAICompatible: true, APIKey: "k", UserAgentName: "acme"})
	if want := []string{version.ProviderUserAgent("acme")}; !slices.Equal(got, want) {
		t.Errorf("named: user-agent=%q, want %q", got, want)
	}
	got = sentUserAgent(t, Config{BaseURL: "https://api.example.com", OpenAICompatible: true, APIKey: "k", Headers: map[string]string{"User-Agent": "mine"}})
	if want := []string{"mine"}; !slices.Equal(got, want) {
		t.Errorf("caller header: user-agent=%q, want %q", got, want)
	}
}

func TestOpenAINonCompatibleKeepsOpenAIUserAgent(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	got := sentUserAgent(t, Config{BaseURL: "https://api.example.com", APIKey: "k"})
	if want := []string{version.ProviderUserAgent("openai")}; !slices.Equal(got, want) {
		t.Errorf("user-agent=%q, want %q", got, want)
	}
}
