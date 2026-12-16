package gateway

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ported from packages/gateway/src/gateway-provider.test.ts (second part: model
// constructors, metadata caching, o11y headers, default instance, the
// authentication matrix, error handling in metadata fetching). TS mocks the
// model, fetcher and OIDC classes (vi.mock) and asserts constructor arguments;
// Go has no such seam, so each claim is asserted on the request the provider
// sends through a fake transport (the "fetch"). getVercelOidcToken is mocked
// in TS: the Go twin is Config.OIDCTokenFunc with a call counter.

const tsgwBase = "https://api.example.com"

// tsgwReq makes the first call of one model kind and returns the request it sent.
func tsgwKindReq(t *testing.T, kind string, cfg Config, ctx context.Context) (*http.Request, *tsgwTransport) {
	t.Helper()
	rt := &tsgwTransport{}
	p := tsgwNew(t, cfg, rt)
	switch kind {
	case "image":
		m, _ := p.ImageModel("openai/gpt-image-1")
		_, _ = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "x"})
	case "video":
		m, _ := p.VideoModel("google/veo-2.0-generate-001")
		_, _ = m.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "x"})
	case "speech":
		m, _ := p.SpeechModel("openai/tts-1")
		_, _ = m.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "x"})
	case "transcription":
		m, _ := p.TranscriptionModel("openai/gpt-4o-transcribe")
		_, _ = m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/mpeg"})
	case "reranking":
		m, _ := p.RerankingModel("cohere/rerank-v3.5")
		_, _ = m.DoRerank(ctx, &provider.RerankOptions{Documents: []string{"a"}, Query: "q"})
	case "embedding":
		m, _ := p.EmbeddingModel("openai/text-embedding-3-small")
		_, _ = m.DoEmbed(ctx, "Hello world", &provider.EmbedModelOptions{})
	case "language":
		m, _ := p.LanguageModel("test-model")
		_, _ = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	default:
		t.Fatalf("unknown kind %s", kind)
	}
	return rt.last(t), rt
}

func tsgwWantReusedHeaders(t *testing.T, h http.Header) {
	t.Helper()
	if h.Get("Authorization") != "Bearer test-api-key" || h.Get("Custom-Header") != "value" || h.Get("Ai-Gateway-Protocol-Version") == "" ||
		h.Get("Ai-Gateway-Auth-Method") != "api-key" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-gateway/") {
		t.Fatalf("headers = %v", h)
	}
}

func tsgwReuse(t *testing.T, kind string, o11y bool) {
	t.Helper()
	ctx := context.WithValue(context.Background(), tsgwCtxKey("x-vercel-id"), "mock-request-id") //nolint:staticcheck // SA1029: the product reads the request id under the plain string key "x-vercel-id" (gateway/provider.go)
	req, rt := tsgwKindReq(t, kind, Config{BaseURL: tsgwBase, APIKey: "test-api-key", Headers: map[string]string{"Custom-Header": "value"}}, ctx)
	tsgwWantReusedHeaders(t, req.Header)
	if len(rt.reqs) == 0 {
		t.Fatal("the configured transport (TS custom fetch) was not used")
	}
	if o11y && req.Header.Get("Ai-O11y-Request-Id") != "mock-request-id" {
		t.Fatalf("o11y request id = %q", req.Header.Get("Ai-O11y-Request-Id"))
	}
}

func tsgwKindBase(t *testing.T, kind string, cfg Config) {
	t.Helper()
	cfg.BaseURL = tsgwBase
	cfg.APIKey = "test-api-key"
	req, _ := tsgwKindReq(t, kind, cfg, context.Background())
	if !strings.HasPrefix(req.URL.String(), tsgwBase+"/") {
		t.Fatalf("url = %s", req.URL)
	}
}

func TestTSPortProviderModelConstructors(t *testing.T) {
	newP := func(t *testing.T) *Provider {
		return tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-api-key"}, &tsgwTransport{})
	}
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewayEmbeddingModel for embeddingModel
	t.Run("embeddingModel", func(t *testing.T) {
		m, err := newP(t).EmbeddingModel("openai/text-embedding-3-small")
		if _, ok := m.(*EmbeddingModel); err != nil || !ok {
			t.Fatalf("model = %T, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewayImageModel for imageModel
	t.Run("imageModel", func(t *testing.T) {
		m, err := newP(t).ImageModel("openai/gpt-image-1")
		if _, ok := m.(*ImageModel); err != nil || !ok || m.Provider() != "gateway" {
			t.Fatalf("model = %T, err = %v", m, err)
		}
		tsgwKindBase(t, "image", Config{})
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should reuse gateway headers and fetch for imageModel
	t.Run("imageModel reuses headers and fetch", func(t *testing.T) { tsgwReuse(t, "image", true) })
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewayVideoModel for videoModel
	t.Run("videoModel", func(t *testing.T) {
		m, err := newP(t).VideoModel("google/veo-2.0-generate-001")
		if _, ok := m.(*VideoModel); err != nil || !ok || m.Provider() != "gateway" {
			t.Fatalf("model = %T, err = %v", m, err)
		}
		tsgwKindBase(t, "video", Config{})
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should reuse gateway headers and fetch for videoModel
	t.Run("videoModel reuses headers and fetch", func(t *testing.T) { tsgwReuse(t, "video", true) })
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewayRerankingModel for rerankingModel
	t.Run("rerankingModel", func(t *testing.T) {
		m, err := newP(t).RerankingModel("cohere/rerank-v3.5")
		if _, ok := m.(*RerankingModel); err != nil || !ok || m.Provider() != "gateway" {
			t.Fatalf("model = %T, err = %v", m, err)
		}
		tsgwKindBase(t, "reranking", Config{})
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewayRerankingModel for reranking alias
	t.Run("reranking alias", func(t *testing.T) {
		m, err := newP(t).Reranking("cohere/rerank-v3.5")
		if _, ok := m.(*RerankingModel); err != nil || !ok {
			t.Fatalf("model = %T, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewaySpeechModel for speechModel
	t.Run("speechModel", func(t *testing.T) {
		m, err := newP(t).SpeechModel("openai/tts-1")
		if _, ok := m.(*SpeechModel); err != nil || !ok || m.Provider() != "gateway" {
			t.Fatalf("model = %T, err = %v", m, err)
		}
		tsgwKindBase(t, "speech", Config{})
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should reuse gateway headers and fetch for speechModel
	t.Run("speechModel reuses headers and fetch", func(t *testing.T) { tsgwReuse(t, "speech", false) })
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewayTranscriptionModel for transcriptionModel
	t.Run("transcriptionModel", func(t *testing.T) {
		m, err := newP(t).TranscriptionModel("openai/gpt-4o-transcribe")
		if _, ok := m.(*TranscriptionModel); err != nil || !ok || m.Provider() != "gateway" {
			t.Fatalf("model = %T, err = %v", m, err)
		}
		tsgwKindBase(t, "transcription", Config{})
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should reuse gateway headers and fetch for transcriptionModel
	t.Run("transcriptionModel reuses headers and fetch", func(t *testing.T) { tsgwReuse(t, "transcription", false) })
}

func TestTSPortProviderLanguageModelConfig(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create provider with correct configuration
	t.Run("correct configuration", func(t *testing.T) {
		req, _ := tsgwKindReq(t, "language", Config{BaseURL: tsgwBase, APIKey: "test-api-key", Headers: map[string]string{"Custom-Header": "value"}}, context.Background())
		h := req.Header
		if req.URL.Host != "api.example.com" || h.Get("Authorization") != "Bearer test-api-key" || h.Get("Custom-Header") != "value" ||
			h.Get("Ai-Gateway-Protocol-Version") == "" || h.Get("Ai-Gateway-Auth-Method") != "api-key" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-gateway/") {
			t.Fatalf("request = %s %v", req.URL, h)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create a provider-owned batch service
	t.Run("provider-owned batch service", func(t *testing.T) {
		rt := &tsgwTransport{body: `{}`}
		p := tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-api-key"}, rt)
		b := p.ExperimentalBatch()
		if b == nil || b.Provider() != "gateway.batch" {
			t.Fatalf("batch = %v", b)
		}
		ctx := context.WithValue(context.Background(), tsgwCtxKey("x-vercel-id"), "mock-request-id") //nolint:staticcheck // SA1029: the product reads the request id under the plain string key "x-vercel-id" (gateway/provider.go)
		_, _ = b.DoGetBatchStatus(ctx, provider.BatchV4OperationOptions{BatchID: "b1"})
		req := rt.last(t)
		if req.URL.Host != "api.example.com" || req.Header.Get("Authorization") != "Bearer test-api-key" || req.Header.Get("Ai-O11y-Request-Id") != "mock-request-id" {
			t.Fatalf("request = %s %v", req.URL, req.Header)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should pass o11y headers to GatewayLanguageModel when environment variables are set
	t.Run("o11y headers from environment", func(t *testing.T) {
		t.Setenv("VERCEL_DEPLOYMENT_ID", "test-deployment")
		t.Setenv("VERCEL_ENV", "test")
		t.Setenv("VERCEL_REGION", "iad1")
		t.Setenv("VERCEL_PROJECT_ID", "prj_test123")
		ctx := context.WithValue(context.Background(), tsgwCtxKey("x-vercel-id"), "test-request-id") //nolint:staticcheck // SA1029: the product reads the request id under the plain string key "x-vercel-id" (gateway/provider.go)
		req, _ := tsgwKindReq(t, "language", Config{BaseURL: tsgwBase, APIKey: "test-api-key"}, ctx)
		want := map[string]string{"Ai-O11y-Deployment-Id": "test-deployment", "Ai-O11y-Environment": "test", "Ai-O11y-Region": "iad1", "Ai-O11y-Request-Id": "test-request-id", "Ai-O11y-Project-Id": "prj_test123"}
		for k, v := range want {
			if req.Header.Get(k) != v {
				t.Errorf("%s = %q, want %q", k, req.Header.Get(k), v)
			}
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should not include undefined o11y headers
	t.Run("no undefined o11y headers", func(t *testing.T) {
		for _, k := range []string{"VERCEL_DEPLOYMENT_ID", "VERCEL_ENV", "VERCEL_REGION", "VERCEL_PROJECT_ID"} {
			t.Setenv(k, "")
		}
		req, _ := tsgwKindReq(t, "language", Config{BaseURL: tsgwBase, APIKey: "test-api-key"}, context.Background())
		for k := range req.Header {
			if strings.HasPrefix(strings.ToLower(k), "ai-o11y-") {
				t.Errorf("unexpected o11y header %s = %q", k, req.Header.Get(k))
			}
		}
	})
}

func tsgwModelsBody(id string) string {
	return `{"models":[{"id":"` + id + `","name":"n","specification":{"specificationVersion":"v4","provider":"test","modelId":"` + id + `"}}]}`
}

// tsgwWaitCount waits for the background metadata refresh to reach n requests.
func tsgwWaitCount(rt *tsgwTransport, n int) int {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rt.mu.Lock()
		c := len(rt.reqs)
		rt.mu.Unlock()
		if c >= n {
			return c
		}
		time.Sleep(5 * time.Millisecond)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.reqs)
}

func tsgwCount(rt *tsgwTransport) int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.reqs)
}

func TestTSPortProviderMetadata(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should fetch available models
	t.Run("fetch available models", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwModelsBody("test-model")}
		p := tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-api-key"}, rt)
		m, err := p.GetAvailableModels(context.Background())
		if err != nil || len(m.Models) != 1 || rt.last(t).URL.String() != tsgwBase+"/config" {
			t.Fatalf("models = %+v, err = %v, url = %v", m, err, rt.reqs)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > metadata caching > should cache metadata for the specified refresh interval
	t.Run("cache for the specified refresh interval", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwModelsBody("test-model")}
		p := tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-api-key", MetadataCacheRefreshMillis: 10000}, rt)
		clock := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		p.nowFn = func() time.Time { return clock }
		get := func() {
			if _, err := p.GetAvailableModels(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		get()
		get()
		if c := tsgwCount(rt); c != 1 {
			t.Fatalf("after 2 immediate calls: %d requests, want 1", c)
		}
		clock = clock.Add(9 * time.Second)
		get()
		if c := tsgwCount(rt); c != 1 {
			t.Fatalf("after 9s: %d requests, want 1", c)
		}
		clock = clock.Add(2 * time.Second)
		get() // Go returns the stale cache and refreshes in the background (documented difference)
		if c := tsgwWaitCount(rt, 2); c != 2 {
			t.Fatalf("after 11s: %d requests, want 2", c)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > metadata caching > should use default 5 minute refresh interval when not specified
	t.Run("default 5 minute refresh interval", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwModelsBody("test-model")}
		p := tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-api-key"}, rt)
		clock := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		p.nowFn = func() time.Time { return clock }
		get := func() {
			if _, err := p.GetAvailableModels(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		get()
		clock = clock.Add(4 * time.Minute)
		get()
		if c := tsgwCount(rt); c != 1 {
			t.Fatalf("after 4m: %d requests, want 1", c)
		}
		clock = clock.Add(2 * time.Minute)
		get()
		if c := tsgwWaitCount(rt, 2); c != 2 {
			t.Fatalf("after 6m: %d requests, want 2", c)
		}
	})
}

func TestTSPortProviderDefaultInstance(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should export a default provider instance
	t.Run("export a default provider instance", func(t *testing.T) {
		t.Setenv("AI_GATEWAY_API_KEY", "")
		g, err := Gateway()
		if err != nil || g == nil {
			t.Fatalf("Gateway() = %v, %v", g, err)
		}
		// Method values: the Go twins of typeof gateway.languageModel / getAvailableModels.
		_ = g.LanguageModel
		_ = g.GetAvailableModels
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should use the default baseURL when none is provided
	t.Run("default baseURL", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwModelsBody("m")}
		p := tsgwNew(t, Config{APIKey: "test-key"}, rt)
		if _, err := p.GetAvailableModels(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := rt.last(t).URL.String(); got != "https://ai-gateway.vercel.sh/v4/ai/config" {
			t.Fatalf("url = %s", got)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should accept empty options
	t.Run("accept empty options", func(t *testing.T) {
		p, err := New(Config{})
		if err != nil || p == nil {
			t.Fatalf("New(Config{}) = %v, %v", p, err)
		}
		if _, err := p.LanguageModel("m"); err != nil {
			t.Fatal(err)
		}
	})
	g := func(t *testing.T) *Provider {
		t.Setenv("AI_GATEWAY_API_KEY", "")
		p, err := Gateway()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should expose imageModel on the default provider and construct model
	t.Run("default provider imageModel", func(t *testing.T) {
		p := g(t)
		m, err := p.ImageModel("openai/gpt-image-1")
		if _, ok := m.(*ImageModel); err != nil || !ok || m.Provider() != "gateway" || p.baseURL != "https://ai-gateway.vercel.sh/v4/ai" {
			t.Fatalf("model = %T, err = %v, base = %s", m, err, p.baseURL)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should expose videoModel on the default provider and construct model
	t.Run("default provider videoModel", func(t *testing.T) {
		p := g(t)
		m, err := p.VideoModel("google/veo-2.0-generate-001")
		if _, ok := m.(*VideoModel); err != nil || !ok || m.Provider() != "gateway" || p.baseURL != "https://ai-gateway.vercel.sh/v4/ai" {
			t.Fatalf("model = %T, err = %v, base = %s", m, err, p.baseURL)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should expose speechModel on the default provider and construct model
	t.Run("default provider speechModel", func(t *testing.T) {
		p := g(t)
		m, err := p.SpeechModel("openai/tts-1")
		if _, ok := m.(*SpeechModel); err != nil || !ok || m.Provider() != "gateway" || p.baseURL != "https://ai-gateway.vercel.sh/v4/ai" {
			t.Fatalf("model = %T, err = %v, base = %s", m, err, p.baseURL)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should expose transcriptionModel on the default provider and construct model
	t.Run("default provider transcriptionModel", func(t *testing.T) {
		p := g(t)
		m, err := p.TranscriptionModel("openai/gpt-4o-transcribe")
		if _, ok := m.(*TranscriptionModel); err != nil || !ok || m.Provider() != "gateway" || p.baseURL != "https://ai-gateway.vercel.sh/v4/ai" {
			t.Fatalf("model = %T, err = %v, base = %s", m, err, p.baseURL)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should override default baseURL when provided
	t.Run("override default baseURL", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwModelsBody("m")}
		p := tsgwNew(t, Config{BaseURL: "https://custom-api.example.com", APIKey: "test-key"}, rt)
		if _, err := p.GetAvailableModels(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := rt.last(t).URL.String(); got != "https://custom-api.example.com/config" {
			t.Fatalf("url = %s", got)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should use apiKey over OIDC token when provided
	t.Run("apiKey over OIDC token", func(t *testing.T) {
		var oidcCalls atomic.Int32
		rt := &tsgwTransport{body: tsgwModelsBody("m")}
		p := tsgwNew(t, Config{APIKey: "test-api-key-123", OIDCTokenFunc: func(context.Context) (string, error) {
			oidcCalls.Add(1)
			return "", errors.New("Should not be called")
		}}, rt)
		if _, err := p.GetAvailableModels(context.Background()); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer test-api-key-123" || h.Get("Ai-Gateway-Auth-Method") != "api-key" || h.Get("User-Agent") == "" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-gateway/") || oidcCalls.Load() != 0 {
			t.Fatalf("headers = %v, oidc calls = %d", h, oidcCalls.Load())
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should use apiKey and teamIdOrSlug for getAvailableModels
	t.Run("apiKey and teamIdOrSlug for getAvailableModels", func(t *testing.T) {
		var oidcCalls atomic.Int32
		rt := &tsgwTransport{body: tsgwModelsBody("m")}
		p := tsgwNew(t, Config{APIKey: "vca_test-token", TeamIDOrSlug: "vercel", OIDCTokenFunc: func(context.Context) (string, error) {
			oidcCalls.Add(1)
			return "x", nil
		}}, rt)
		if _, err := p.GetAvailableModels(context.Background()); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer vca_test-token" || h.Get("X-Vercel-Ai-Gateway-Team") != "vercel" || oidcCalls.Load() != 0 {
			t.Fatalf("headers = %v, oidc calls = %d", h, oidcCalls.Load())
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > default exported provider > should use OIDC and teamIdOrSlug for getAvailableModels when no apiKey is configured
	t.Run("OIDC and teamIdOrSlug for getAvailableModels", func(t *testing.T) {
		var oidcCalls atomic.Int32
		rt := &tsgwTransport{body: tsgwModelsBody("m")}
		p := tsgwNew(t, Config{TeamIDOrSlug: "vercel", OIDCTokenFunc: func(context.Context) (string, error) {
			oidcCalls.Add(1)
			return "oidc-token", nil
		}}, rt)
		if _, err := p.GetAvailableModels(context.Background()); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer oidc-token" || h.Get("Ai-Gateway-Auth-Method") != "oidc" || h.Get("X-Vercel-Ai-Gateway-Team") != "vercel" || oidcCalls.Load() == 0 {
			t.Fatalf("headers = %v, oidc calls = %d", h, oidcCalls.Load())
		}
	})
}

// The authentication scenarios of the TS test (authTestCases). The mocked
// getVercelOidcToken is Config.OIDCTokenFunc (empty oidc = rejects).
type tsgwAuthCase struct {
	name      string
	envAPIKey string
	optAPIKey string
	oidc      string // "" = the mock rejects
	success   bool
	method    string
}

var tsgwAuthCases = []tsgwAuthCase{
	{"no auth at all", "", "", "", false, ""},
	{"valid oidc, invalid api key", "", "invalid-api-key", "valid-oidc-token-12345", true, "api-key"},
	{"invalid oidc, valid api key", "", "gw_valid_api_key_12345", "", true, "api-key"},
	{"no oidc, invalid api key", "invalid-api-key", "", "", true, "api-key"},
	{"no oidc, valid api key", "gw_valid_api_key_12345", "", "", true, "api-key"},
	{"valid oidc, no api key", "", "", "valid-oidc-token-12345", true, "oidc"},
	{"valid oidc, valid api key", "gw_valid_api_key_12345", "", "valid-oidc-token-12345", true, "api-key"},
	{"valid oidc, valid options api key", "", "gw_valid_options_api_key_12345", "valid-oidc-token-12345", true, "api-key"},
	{"invalid oidc, no api key", "", "", "", false, ""},
	{"invalid oidc, invalid api key", "invalid-api-key", "", "", true, "api-key"},
}

func tsgwOIDCFunc(tc string, calls *atomic.Int32) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		calls.Add(1)
		if tc == "" {
			return "", gatewayerrors.NewGatewayAuthenticationError("OIDC token not available", 401, nil, "")
		}
		return tc, nil
	}
}

// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > getGatewayAuthToken function > should handle ${testCase.name}
func TestTSPortProviderAuthMatrixResolver(t *testing.T) {
	for _, tc := range tsgwAuthCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AI_GATEWAY_API_KEY", tc.envAPIKey)
			var calls atomic.Int32
			cfg := Config{APIKey: tc.optAPIKey, OIDCTokenFunc: tsgwOIDCFunc(tc.oidc, &calls)}
			token, method, err := resolveGatewayAuthToken(context.Background(), cfg)
			if !tc.success {
				if err == nil {
					t.Fatalf("want an error, got token %q", token)
				}
				return
			}
			if err != nil || method != tc.method {
				t.Fatalf("method = %q, err = %v, want %q", method, err, tc.method)
			}
			if tc.method == "api-key" {
				want := tc.optAPIKey
				if want == "" {
					want = tc.envAPIKey
				}
				if token != want {
					t.Fatalf("token = %q, want %q", token, want)
				}
				if tc.optAPIKey != "" && calls.Load() != 0 {
					t.Fatalf("OIDC was called %d times with an options key", calls.Load())
				}
			} else if token != tc.oidc || calls.Load() == 0 {
				t.Fatalf("token = %q, oidc calls = %d", token, calls.Load())
			}
		})
	}
}

// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > createGateway authentication > should handle provider creation with ${testCase.name}
func TestTSPortProviderAuthMatrixCreate(t *testing.T) {
	for _, tc := range tsgwAuthCases {
		t.Run(tc.name, func(t *testing.T) {
			rt := &tsgwTransport{}
			var calls atomic.Int32
			p := tsgwNew(t, Config{BaseURL: "https://test-gateway.example.com", APIKey: tc.optAPIKey, MetadataCacheRefreshMillis: 0, OIDCTokenFunc: tsgwOIDCFunc(tc.oidc, &calls)}, rt)
			t.Setenv("AI_GATEWAY_API_KEY", tc.envAPIKey)
			m, _ := p.LanguageModel("test-model")
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
			if !tc.success {
				if err == nil || !regexp.MustCompile(`(?i)authentication|token`).MatchString(err.Error()) {
					t.Fatalf("error = %v, want /authentication|token/i", err)
				}
				return
			}
			h := rt.last(t).Header
			if h.Get("Ai-Gateway-Auth-Method") != tc.method {
				t.Fatalf("auth method = %q, want %q (err %v)", h.Get("Ai-Gateway-Auth-Method"), tc.method, err)
			}
			if tc.method == "oidc" && calls.Load() == 0 {
				t.Fatal("OIDC was not called")
			}
			if tc.method == "api-key" && tc.optAPIKey != "" && calls.Load() != 0 {
				t.Fatalf("OIDC was called %d times with an options key", calls.Load())
			}
		})
	}
}

func TestTSPortProviderEnvironmentEdgeCases(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Environment variable edge cases > should handle empty string environment variables as undefined
	t.Run("empty string environment variables as undefined", func(t *testing.T) {
		t.Setenv("VERCEL_OIDC_TOKEN", "")
		t.Setenv("AI_GATEWAY_API_KEY", "")
		oidcErr := gatewayerrors.NewGatewayAuthenticationError("OIDC token not available", 401, nil, "")
		cfg := Config{OIDCTokenFunc: func(context.Context) (string, error) { return "", oidcErr }}
		_, _, err := resolveGatewayAuthToken(context.Background(), cfg)
		// TS getGatewayAuthToken rethrows the OIDC error itself; the Go resolver
		// wraps it in the contextual authentication error (TS getHeaders does
		// the same wrap), so the OIDC error is found through errors.Is.
		if err == nil || !errors.Is(err, oidcErr) {
			t.Fatalf("error = %v, want the OIDC error in its chain", err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Environment variable edge cases > should handle whitespace-only environment variables
	t.Run("whitespace-only environment variables", func(t *testing.T) {
		t.Setenv("VERCEL_OIDC_TOKEN", "   ")
		t.Setenv("AI_GATEWAY_API_KEY", "\t\n ")
		token, method, err := resolveGatewayAuthToken(context.Background(), Config{})
		if err != nil || method != "api-key" || token != "\t\n " {
			t.Fatalf("token = %q, method = %q, err = %v", token, method, err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Environment variable edge cases > should prioritize options.apiKey over all environment variables
	t.Run("options.apiKey over all environment variables", func(t *testing.T) {
		t.Setenv("VERCEL_OIDC_TOKEN", "env-oidc-token")
		t.Setenv("AI_GATEWAY_API_KEY", "env-api-key")
		var calls atomic.Int32
		token, method, err := resolveGatewayAuthToken(context.Background(), Config{APIKey: "options-api-key", OIDCTokenFunc: tsgwOIDCFunc("x", &calls)})
		if err != nil || method != "api-key" || token != "options-api-key" || calls.Load() != 0 {
			t.Fatalf("token = %q, method = %q, err = %v, oidc calls = %d", token, method, err, calls.Load())
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Environment variable edge cases > should surface OIDC error as cause when authentication fails
	t.Run("OIDC error as cause when authentication fails", func(t *testing.T) {
		t.Setenv("VERCEL_OIDC_TOKEN", "")
		t.Setenv("AI_GATEWAY_API_KEY", "")
		oidcErr := errors.New("OIDC token generation failed: project not linked")
		rt := &tsgwTransport{}
		p := tsgwNew(t, Config{OIDCTokenFunc: func(context.Context) (string, error) { return "", oidcErr }}, rt)
		m, _ := p.LanguageModel("test-model")
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		var ae *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &ae) {
			t.Fatalf("error = %T %v, want GatewayAuthenticationError", err, err)
		}
		if !errors.Is(ae, oidcErr) || errors.Unwrap(ae) != oidcErr {
			t.Errorf("cause = %v, want the OIDC error itself", errors.Unwrap(ae))
		}
		if !strings.Contains(ae.Error(), "No authentication provided") {
			t.Errorf("message = %q", ae.Error())
		}
	})
}

func TestTSPortProviderAuthPrecedence(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Authentication precedence > should prefer options.apiKey over AI_GATEWAY_API_KEY
	t.Run("options.apiKey over AI_GATEWAY_API_KEY", func(t *testing.T) {
		t.Setenv("AI_GATEWAY_API_KEY", "env-api-key")
		var calls atomic.Int32
		token, method, err := resolveGatewayAuthToken(context.Background(), Config{APIKey: "options-api-key", OIDCTokenFunc: tsgwOIDCFunc("x", &calls)})
		if err != nil || method != "api-key" || token != "options-api-key" || calls.Load() != 0 {
			t.Fatalf("token = %q, method = %q, err = %v, oidc calls = %d", token, method, err, calls.Load())
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Authentication precedence > should prefer AI_GATEWAY_API_KEY over OIDC token
	t.Run("AI_GATEWAY_API_KEY over OIDC token", func(t *testing.T) {
		t.Setenv("VERCEL_OIDC_TOKEN", "oidc-token")
		t.Setenv("AI_GATEWAY_API_KEY", "env-api-key")
		var calls atomic.Int32
		token, method, err := resolveGatewayAuthToken(context.Background(), Config{OIDCTokenFunc: tsgwOIDCFunc("oidc-token", &calls)})
		if err != nil || method != "api-key" || token != "env-api-key" || calls.Load() != 0 {
			t.Fatalf("token = %q, method = %q, err = %v, oidc calls = %d", token, method, err, calls.Load())
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Authentication precedence > should fall back to OIDC when no API keys are available
	t.Run("fall back to OIDC", func(t *testing.T) {
		t.Setenv("VERCEL_OIDC_TOKEN", "oidc-token")
		t.Setenv("AI_GATEWAY_API_KEY", "")
		var calls atomic.Int32
		token, method, err := resolveGatewayAuthToken(context.Background(), Config{OIDCTokenFunc: tsgwOIDCFunc("oidc-token", &calls)})
		if err != nil || method != "oidc" || token != "oidc-token" || calls.Load() == 0 {
			t.Fatalf("token = %q, method = %q, err = %v, oidc calls = %d", token, method, err, calls.Load())
		}
	})
}

func TestTSPortProviderRealWorldAuth(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Real-world usage scenarios > should work in Vercel deployment with OIDC
	t.Run("Vercel deployment with OIDC", func(t *testing.T) {
		var calls atomic.Int32
		rt := &tsgwTransport{}
		p := tsgwNew(t, Config{OIDCTokenFunc: tsgwOIDCFunc("vercel-deployment-oidc-token", &calls)}, rt)
		t.Setenv("VERCEL_OIDC_TOKEN", "vercel-deployment-oidc-token")
		t.Setenv("VERCEL_DEPLOYMENT_ID", "dpl_12345")
		t.Setenv("VERCEL_ENV", "production")
		t.Setenv("VERCEL_REGION", "iad1")
		t.Setenv("AI_GATEWAY_API_KEY", "")
		m, _ := p.LanguageModel("test-model")
		_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer vercel-deployment-oidc-token" || h.Get("Ai-Gateway-Auth-Method") != "oidc" || calls.Load() == 0 {
			t.Fatalf("headers = %v, oidc calls = %d", h, calls.Load())
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Real-world usage scenarios > should work in local development with API key
	t.Run("local development with API key", func(t *testing.T) {
		var calls atomic.Int32
		rt := &tsgwTransport{body: tsgwModelsBody("m")}
		p := tsgwNew(t, Config{OIDCTokenFunc: tsgwOIDCFunc("x", &calls)}, rt)
		t.Setenv("AI_GATEWAY_API_KEY", "local-dev-api-key")
		m, err := p.GetAvailableModels(context.Background())
		if err != nil || m == nil || calls.Load() != 0 {
			t.Fatalf("models = %v, err = %v, oidc calls = %d", m, err, calls.Load())
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Authentication Comprehensive Tests > Real-world usage scenarios > should work with explicit API key override
	t.Run("explicit API key override", func(t *testing.T) {
		var calls atomic.Int32
		rt := &tsgwTransport{body: tsgwModelsBody("m")}
		p := tsgwNew(t, Config{APIKey: "explicit-user-api-key", OIDCTokenFunc: tsgwOIDCFunc("should-not-be-used", &calls)}, rt)
		t.Setenv("VERCEL_OIDC_TOKEN", "should-not-be-used")
		t.Setenv("AI_GATEWAY_API_KEY", "should-not-be-used-either")
		m, err := p.GetAvailableModels(context.Background())
		if err != nil || m == nil || calls.Load() != 0 {
			t.Fatalf("models = %v, err = %v, oidc calls = %d", m, err, calls.Load())
		}
		if rt.last(t).Header.Get("Authorization") != "Bearer explicit-user-api-key" {
			t.Fatalf("authorization = %q", rt.last(t).Header.Get("Authorization"))
		}
	})
}

func TestTSPortProviderErrorsAndDefaults(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getCredits method > should handle errors from the credits endpoint
	t.Run("errors from the credits endpoint", func(t *testing.T) {
		rt := &tsgwTransport{err: errors.New("Credits service unavailable")}
		p := tsgwNew(t, Config{APIKey: "test-key"}, rt)
		_, err := p.GetCredits(context.Background())
		if err == nil || !strings.Contains(err.Error(), "Credits service unavailable") {
			t.Fatalf("error = %v", err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getSpendReport method > should fetch spend report successfully
	t.Run("fetch spend report successfully", func(t *testing.T) {
		// TS mocks the post-transform object; Go is fed the wire body (total_cost, request_count).
		rt := &tsgwTransport{body: `{"results":[{"day":"2026-03-01","total_cost":10.5,"request_count":25}]}`}
		p := tsgwNew(t, Config{APIKey: "test-key"}, rt)
		r, err := p.GetSpendReport(context.Background(), SpendReportParams{StartDate: "2026-03-01", EndDate: "2026-03-25"})
		if err != nil || len(r.Results) != 1 || r.Results[0].Day != "2026-03-01" || r.Results[0].TotalCost != 10.5 || r.Results[0].RequestCount != 25 {
			t.Fatalf("report = %+v, err = %v", r, err)
		}
		if u := rt.last(t).URL; u.Scheme+"://"+u.Host != "https://ai-gateway.vercel.sh" || rt.last(t).Header.Get("Authorization") == "" {
			t.Fatalf("url = %s", u)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getSpendReport method > should handle errors from the spend report endpoint
	t.Run("errors from the spend report endpoint", func(t *testing.T) {
		rt := &tsgwTransport{err: errors.New("Reporting service unavailable")}
		p := tsgwNew(t, Config{APIKey: "test-key"}, rt)
		_, err := p.GetSpendReport(context.Background(), SpendReportParams{StartDate: "2026-03-01", EndDate: "2026-03-25"})
		if err == nil || !strings.Contains(err.Error(), "Reporting service unavailable") {
			t.Fatalf("error = %v", err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getSpendReport method > should be available on the default gateway export
	t.Run("available on the default gateway export", func(t *testing.T) {
		t.Setenv("AI_GATEWAY_API_KEY", "")
		g, err := Gateway()
		if err != nil {
			t.Fatal(err)
		}
		var _ = g.GetSpendReport
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Error handling in metadata fetching > should convert metadata fetch errors to Gateway errors
	t.Run("convert metadata fetch errors to Gateway errors", func(t *testing.T) {
		// TS throws GatewayInternalServerError from the mocked fetcher; the Go twin throws it from the transport.
		thrown := gatewayerrors.NewGatewayInternalServerError("Database connection failed", 500, nil, "")
		rt := &tsgwTransport{err: thrown}
		p := tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-key"}, rt)
		_, err := p.GetAvailableModels(context.Background())
		var ie *gatewayerrors.GatewayInternalServerError
		if !errors.As(err, &ie) || ie.GetStatusCode() != 500 || !strings.Contains(ie.Error(), "Database connection failed") {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Error handling in metadata fetching > should not double-wrap Gateway errors from metadata fetch
	t.Run("not double-wrap Gateway errors from metadata fetch", func(t *testing.T) {
		original := gatewayerrors.NewGatewayAuthenticationError("Invalid token", 401, nil, "")
		rt := &tsgwTransport{err: original}
		p := tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-key"}, rt)
		_, err := p.GetAvailableModels(context.Background())
		var ae *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &ae) || ae != original || ae.Error() != "Invalid token" {
			t.Fatalf("error = %T %v, want the same instance", err, err)
		}
	})
	noRequest := func(t *testing.T, id string, body string) {
		t.Helper()
		rt := &tsgwTransport{body: body}
		p := tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-key"}, rt)
		m, err := p.LanguageModel(id)
		if err != nil || m == nil {
			t.Fatalf("model = %v, err = %v", m, err)
		}
		if len(rt.reqs) != 0 {
			t.Fatalf("creating the model sent %d requests", len(rt.reqs))
		}
		_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		req := rt.last(t)
		if req.URL.Host != "api.example.com" || req.Header.Get("Authorization") != "Bearer test-key" || m.ModelID() != id {
			t.Fatalf("request = %s %v", req.URL, req.Header)
		}
	}
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Error handling in metadata fetching > should handle model specification errors
	t.Run("model specification errors", func(t *testing.T) {
		noRequest(t, "test-model", `{"models":[{"id":"test-model","specification":{"provider":"test","specificationVersion":"v2","modelId":"test-model"}}]}`)
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Error handling in metadata fetching > should create language model for any modelId
	t.Run("language model for any modelId", func(t *testing.T) {
		noRequest(t, "any-model-id", tsgwModelsBody("model-1"))
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > Error handling in metadata fetching > should handle non-existent model requests
	t.Run("non-existent model requests", func(t *testing.T) {
		noRequest(t, "non-existent-model", "")
	})
}

func TestTSPortProviderAliases(t *testing.T) {
	newP := func(t *testing.T) *Provider {
		return tsgwNew(t, Config{BaseURL: tsgwBase, APIKey: "test-api-key"}, &tsgwTransport{})
	}
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewaySpeechModel for speech alias
	t.Run("speech alias", func(t *testing.T) {
		m, err := newP(t).Speech("openai/tts-1")
		if _, ok := m.(*SpeechModel); err != nil || !ok {
			t.Fatalf("model = %T, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should create GatewayTranscriptionModel for transcription alias
	t.Run("transcription alias", func(t *testing.T) {
		m, err := newP(t).Transcription("openai/gpt-4o-transcribe")
		if _, ok := m.(*TranscriptionModel); err != nil || !ok {
			t.Fatalf("model = %T, err = %v", m, err)
		}
	})
}
