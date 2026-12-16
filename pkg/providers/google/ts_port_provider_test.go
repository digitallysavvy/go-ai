package google

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of packages/google/src/google-provider.test.ts. The TS file replaces
// the model classes with vi.fn() mocks and asserts the constructor arguments.
// Go has no model-class mock seam, so each case asserts the same configuration
// through what the model exposes (Provider(), SupportedURLs()) or through the
// request it sends to a recording RoundTripper (URL, headers, ids); the
// "expect.any(Function)" members of the TS config have no Go counterpart.

type providerCapture struct {
	mu     sync.Mutex
	reqs   []*http.Request
	bodies [][]byte
	body   string // response body, "" means an empty 200 JSON object
}

func (c *providerCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	var sent []byte
	if r.Body != nil {
		sent, _ = io.ReadAll(r.Body)
	}
	c.mu.Lock()
	c.reqs = append(c.reqs, r)
	c.bodies = append(c.bodies, sent)
	c.mu.Unlock()
	body := c.body
	if body == "" {
		body = `{}`
	}
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (c *providerCapture) first(t *testing.T) *http.Request {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.reqs) == 0 {
		t.Fatal("no request was sent")
	}
	return c.reqs[0]
}

func capturedGoogle(cfg Config) (*Provider, *providerCapture) {
	c := &providerCapture{}
	cfg.APIKey = "test-api-key"
	cfg.HTTPClient = &http.Client{Transport: c}
	return New(cfg), c
}

func providerSupports(m map[string][]string, mediaType, url string) bool {
	return providerutils.MatchesSupportedURL(providerutils.CompileSupportedURLPatterns(m), mediaType, url)
}

func TestTSPortGoogleProviderModels(t *testing.T) {
	ctx := context.Background()
	gen := func(m provider.LanguageModel) {
		_, _ = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	}

	// TS: packages/google/src/google-provider.test.ts :: google-provider > should create a language model with default settings
	t.Run("language default", func(t *testing.T) {
		p, c := capturedGoogle(Config{})
		m, _ := p.LanguageModel("gemini-pro")
		if m.Provider() != "google.generative-ai" || m.ModelID() != "gemini-pro" {
			t.Fatalf("provider = %q, id = %q", m.Provider(), m.ModelID())
		}
		if m.(interface{ SupportedURLs() map[string][]string }).SupportedURLs()["*"] == nil {
			t.Fatal("no supportedUrls")
		}
		gen(m)
		r := c.first(t)
		if r.URL.String() != "https://generativelanguage.googleapis.com/v1beta/models/gemini-pro:generateContent" {
			t.Fatalf("URL = %s", r.URL)
		}
		if r.Header.Get("x-goog-api-key") != "test-api-key" {
			t.Fatalf("headers = %v", r.Header)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google-provider > should create an embedding model with correct settings
	t.Run("embedding", func(t *testing.T) {
		p, c := capturedGoogle(Config{})
		m, _ := p.EmbeddingModel("embedding-001")
		if m.Provider() != "google.generative-ai" {
			t.Fatalf("provider = %q", m.Provider())
		}
		_, _ = m.DoEmbed(ctx, "x", nil)
		r := c.first(t)
		if !strings.HasPrefix(r.URL.String(), "https://generativelanguage.googleapis.com/v1beta/models/embedding-001:") || r.Header.Get("x-goog-api-key") != "test-api-key" {
			t.Fatalf("URL = %s, headers = %v", r.URL, r.Header)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google-provider > should pass custom headers to the model constructor
	t.Run("custom headers", func(t *testing.T) {
		p, c := capturedGoogle(Config{Headers: map[string]string{"Custom-Header": "custom-value"}})
		m, _ := p.LanguageModel("gemini-pro")
		gen(m)
		r := c.first(t)
		if r.Header.Get("x-goog-api-key") != "test-api-key" || r.Header.Get("custom-header") != "custom-value" {
			t.Fatalf("headers = %v", r.Header)
		}
		// TS pins VERSION to 0.0.0-test; Go has its own version suffix.
		if ua := r.Header.Get("user-agent"); !strings.Contains(ua, "ai-sdk-google/") {
			t.Fatalf("user-agent = %q", ua)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google-provider > should pass custom generateId function to the model constructor
	t.Run("custom generateId", func(t *testing.T) {
		p, c := capturedGoogle(Config{GenerateID: func() string { return "custom-id" }})
		c.body = `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f","args":{}}}]},"finishReason":"STOP"}]}`
		m, _ := p.LanguageModel("gemini-pro")
		res, err := m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		if err != nil || len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "custom-id" {
			t.Fatalf("err = %v, result = %+v", err, res)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google-provider > should use chat method to create a model
	t.Run("chat", func(t *testing.T) {
		p, _ := capturedGoogle(Config{})
		m, err := p.LanguageModel("gemini-pro")
		if err != nil || m.ModelID() != "gemini-pro" {
			t.Fatalf("model = %v, err = %v", m, err)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google-provider > should use custom baseURL when provided
	t.Run("custom baseURL", func(t *testing.T) {
		p, c := capturedGoogle(Config{BaseURL: "https://custom-endpoint.example.com"})
		m, _ := p.LanguageModel("gemini-pro")
		gen(m)
		if got := c.first(t).URL.String(); got != "https://custom-endpoint.example.com/models/gemini-pro:generateContent" {
			t.Fatalf("URL = %s", got)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google-provider > should create an image model with default settings
	t.Run("image default", func(t *testing.T) {
		p, c := capturedGoogle(Config{})
		m, _ := p.ImageModel("gemini-2.5-flash-image")
		if m.Provider() != "google.generative-ai" {
			t.Fatalf("provider = %q", m.Provider())
		}
		_, _ = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat"})
		r := c.first(t)
		if !strings.HasPrefix(r.URL.String(), "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash-image:") || r.Header.Get("x-goog-api-key") != "test-api-key" {
			t.Fatalf("URL = %s, headers = %v", r.URL, r.Header)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google-provider > should create an image model with custom maxImagesPerCall
	// The TS assertion is on the mocked constructor arguments (id, settings,
	// config{provider,headers,baseURL}); here the settings are asserted through
	// MaxImagesPerCall and the config through Provider() and the request URL
	// and API key header of a call.
	t.Run("image custom maxImagesPerCall", func(t *testing.T) {
		p, c := capturedGoogle(Config{})
		three := 3
		m, err := p.ImageModelWithSettings("gemini-2.5-flash-image", &ImageModelSettings{MaxImagesPerCall: &three})
		if err != nil {
			t.Fatal(err)
		}
		if m.Provider() != "google.generative-ai" {
			t.Fatalf("provider = %q", m.Provider())
		}
		if got := m.(interface{ MaxImagesPerCall() int }).MaxImagesPerCall(); got != 3 {
			t.Fatalf("MaxImagesPerCall = %d, want 3", got)
		}
		_, _ = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat"})
		r := c.first(t)
		if !strings.HasPrefix(r.URL.String(), "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash-image:") || r.Header.Get("x-goog-api-key") != "test-api-key" {
			t.Fatalf("URL = %s, headers = %v", r.URL, r.Header)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google provider - custom provider name > should use custom provider name when specified
	t.Run("custom name", func(t *testing.T) {
		p, _ := capturedGoogle(Config{Name: "my-gemini-proxy"})
		m, _ := p.LanguageModel("gemini-pro")
		if m.Provider() != "my-gemini-proxy" {
			t.Fatalf("provider = %q", m.Provider())
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google provider - custom provider name > should default to google.generative-ai when name not specified
	t.Run("default name", func(t *testing.T) {
		p, _ := capturedGoogle(Config{})
		m, _ := p.LanguageModel("gemini-pro")
		if m.Provider() != "google.generative-ai" {
			t.Fatalf("provider = %q", m.Provider())
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google provider - speech > should create a speech model with default settings
	t.Run("speech default", func(t *testing.T) {
		p, c := capturedGoogle(Config{})
		m, _ := p.SpeechModel("gemini-2.5-flash-preview-tts")
		if m.Provider() != "google.generative-ai.speech" {
			t.Fatalf("provider = %q", m.Provider())
		}
		_, _ = m.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "hi"})
		r := c.first(t)
		if r.URL.String() != "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash-preview-tts:generateContent" || r.Header.Get("x-goog-api-key") != "test-api-key" {
			t.Fatalf("URL = %s, headers = %v", r.URL, r.Header)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google provider - speech > should create a speech model via speechModel()
	t.Run("speechModel", func(t *testing.T) {
		p, _ := capturedGoogle(Config{})
		m, _ := p.SpeechModel("gemini-2.5-pro-preview-tts")
		if m.Provider() != "google.generative-ai.speech" || m.ModelID() != "gemini-2.5-pro-preview-tts" {
			t.Fatalf("provider = %q, id = %q", m.Provider(), m.ModelID())
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google provider - speech > should use custom baseURL for speech model when provided
	t.Run("speech custom baseURL", func(t *testing.T) {
		p, c := capturedGoogle(Config{BaseURL: "https://custom-endpoint.example.com"})
		m, _ := p.SpeechModel("gemini-2.5-flash-preview-tts")
		_, _ = m.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "hi"})
		if got := c.first(t).URL.String(); got != "https://custom-endpoint.example.com/models/gemini-2.5-flash-preview-tts:generateContent" {
			t.Fatalf("URL = %s", got)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google provider - video > should create a video model with default settings
	t.Run("video default", func(t *testing.T) {
		p, c := capturedGoogle(Config{})
		m, _ := p.VideoModel("veo-3.1-generate-preview")
		if m.Provider() != "google.generative-ai" {
			t.Fatalf("provider = %q", m.Provider())
		}
		_, _ = m.(*VideoModel).DoStart(ctx, &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "a", N: 1}})
		r := c.first(t)
		if r.URL.String() != "https://generativelanguage.googleapis.com/v1beta/models/veo-3.1-generate-preview:predictLongRunning" || r.Header.Get("x-goog-api-key") != "test-api-key" {
			t.Fatalf("URL = %s, headers = %v", r.URL, r.Header)
		}
	})

	// TS: packages/google/src/google-provider.test.ts :: google provider - video > should use custom baseURL for video model when provided
	t.Run("video custom baseURL", func(t *testing.T) {
		p, c := capturedGoogle(Config{BaseURL: "https://custom-endpoint.example.com"})
		m, _ := p.VideoModel("veo-3.1-generate")
		_, _ = m.(*VideoModel).DoStart(ctx, &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "a", N: 1}})
		if got := c.first(t).URL.String(); got != "https://custom-endpoint.example.com/models/veo-3.1-generate:predictLongRunning" {
			t.Fatalf("URL = %s", got)
		}
	})
}

// TS: packages/google/src/google-provider.test.ts :: google-provider > should include YouTube URLs in supportedUrls
func TestTSPortGoogleProviderYouTubeSupportedURLs(t *testing.T) {
	p, _ := capturedGoogle(Config{})
	m, _ := p.LanguageModel("gemini-pro")
	patterns := m.(*LanguageModel).SupportedURLs()
	if patterns["*"] == nil {
		t.Fatal("no '*' patterns")
	}
	for url, want := range map[string]bool{
		"https://generativelanguage.googleapis.com/v1beta/files/test123": true,
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":                    true,
		"https://youtube.com/watch?v=dQw4w9WgXcQ":                        true,
		"https://youtu.be/dQw4w9WgXcQ":                                   true,
		"https://example.com":                                            false,
		"https://vimeo.com/123456789":                                    false,
		"https://youtube.com/channel/UCdQw4w9WgXcQ":                      false,
	} {
		// the TS check runs the '*' patterns only
		if got := providerSupports(map[string][]string{"*": patterns["*"]}, "video/mp4", url); got != want {
			t.Errorf("%s: supported = %v, want %v", url, got, want)
		}
	}
}

// TS: packages/google/src/google-provider.test.ts :: google-provider > should support default and configured Google file URLs with a custom baseURL
func TestTSPortGoogleProviderFileURLsWithCustomBaseURL(t *testing.T) {
	p, _ := capturedGoogle(Config{BaseURL: "https://custom-endpoint.example.com/v1beta"})
	m, _ := p.LanguageModel("gemini-2.0-flash")
	su := m.(*LanguageModel).SupportedURLs()
	for _, url := range []string{
		"https://generativelanguage.googleapis.com/v1beta/files/google-file",
		"https://custom-endpoint.example.com/v1beta/files/custom-file",
	} {
		if !providerSupports(su, "text/markdown", url) {
			t.Errorf("%s not supported", url)
		}
	}
	if providerSupports(su, "text/markdown", "https://example.com/files/unsupported-file") {
		t.Error("unrelated file URL supported")
	}
}

// TS: packages/google/src/google-provider.test.ts :: google-provider > should support documented external HTTPS URLs for Gemini models that accept external URLs
func TestTSPortGoogleProviderExternalHTTPSURLs(t *testing.T) {
	p, _ := capturedGoogle(Config{})
	m, _ := p.LanguageModel("gemini-3.5-flash")
	su := m.(*LanguageModel).SupportedURLs()
	for _, mt := range []string{"text/html", "text/css", "text/plain", "text/xml", "text/csv", "text/rtf", "text/javascript", "application/json",
		"application/pdf", "image/bmp", "image/jpeg", "image/png", "image/webp", "video/mp4", "video/mpeg", "video/quicktime", "video/avi",
		"video/x-flv", "video/mpg", "video/webm", "video/wmv", "video/3gpp"} {
		if !providerSupports(su, mt, "https://example.com/file") {
			t.Errorf("%s not supported for https", mt)
		}
	}
	if providerSupports(su, "text/plain", "http://example.com/file.txt") {
		t.Error("http URL supported")
	}
	if providerSupports(su, "text/markdown", "https://example.com/file.md") {
		t.Error("text/markdown supported")
	}
}

// TS: packages/google/src/google-provider.test.ts :: google-provider > should not support external HTTPS URLs for Gemini 2.0 models
func TestTSPortGoogleProviderNoExternalURLsForGemini20(t *testing.T) {
	p, _ := capturedGoogle(Config{})
	m, _ := p.LanguageModel("gemini-2.0-flash")
	if providerSupports(m.(*LanguageModel).SupportedURLs(), "text/plain", "https://example.com/file.txt") {
		t.Fatal("external https URL supported for gemini-2.0")
	}
}

// TS: packages/google/src/google-provider.test.ts :: google-provider > should only advertise URL support shared by all batch models
func TestTSPortGoogleProviderBatchSupportedURLs(t *testing.T) {
	p, _ := capturedGoogle(Config{})
	su := p.ExperimentalBatch().(*Batch).SupportedURLs()
	if providerSupports(su, "text/plain", "https://example.com/file.txt") {
		t.Error("external URL supported by batch")
	}
	if !providerSupports(su, "text/plain", "https://generativelanguage.googleapis.com/v1beta/files/file-1") {
		t.Error("Google file URL not supported by batch")
	}
}
