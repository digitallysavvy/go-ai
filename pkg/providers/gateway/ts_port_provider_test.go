package gateway

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ported from packages/gateway/src/gateway-provider.test.ts. The TS file mocks
// GatewayLanguageModel, GatewayFetchMetadata, GatewaySpendReport and
// getVercelOidcToken and asserts what the provider passes to them (the
// `headers` function, the base URL, the fetch). Go has no such seam: the same
// claims are asserted on the request the provider sends through a fake
// transport. The user-agent is checked by its "ai-sdk-gateway/" prefix (TS
// pins version 0.0.0-test). The OIDC token comes from the request context
// (ContextWithVercelOIDCToken), the Go counterpart of the mocked
// getVercelOidcToken.

type tsgwTransport struct {
	mu     sync.Mutex
	reqs   []*http.Request
	status int
	body   string
	err    error
}

func (r *tsgwTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	status, body, err := r.status, r.body, r.err
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if status == 0 {
		status = 200
	}
	if body == "" {
		body = "{}"
	}
	return &http.Response{StatusCode: status, Request: req, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (r *tsgwTransport) last(t *testing.T) *http.Request {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		t.Fatal("no request was sent")
	}
	return r.reqs[len(r.reqs)-1]
}

func tsgwNew(t *testing.T, cfg Config, rt *tsgwTransport) *Provider {
	t.Helper()
	t.Setenv("AI_GATEWAY_API_KEY", "")
	t.Setenv("VERCEL_OIDC_TOKEN", "")
	cfg.HTTPClient = &http.Client{Transport: rt}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// tsgwLanguageHeaders makes one language-model call and returns its headers.
func tsgwLanguageHeaders(t *testing.T, cfg Config, ctx context.Context) http.Header {
	t.Helper()
	rt := &tsgwTransport{}
	p := tsgwNew(t, cfg, rt)
	m, err := p.LanguageModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	return rt.last(t).Header
}

func TestTSPortProviderAuthHeaders(t *testing.T) {
	custom := map[string]string{"Custom-Header": "value"}
	userAgent := func(t *testing.T, h http.Header) {
		t.Helper()
		if !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-gateway/") {
			t.Errorf("user-agent = %q", h.Get("User-Agent"))
		}
	}
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should use OIDC token when no API key is provided
	t.Run("OIDC token without API key", func(t *testing.T) {
		ctx := ContextWithVercelOIDCToken(context.Background(), "mock-oidc-token")
		h := tsgwLanguageHeaders(t, Config{BaseURL: "https://api.example.com", Headers: custom}, ctx)
		if h.Get("Authorization") != "Bearer mock-oidc-token" || h.Get("Custom-Header") != "value" || h.Get("Ai-Gateway-Protocol-Version") == "" || h.Get("Ai-Gateway-Auth-Method") != "oidc" || h.Get("X-Vercel-Ai-Gateway-Team") != "" {
			t.Fatalf("headers = %v", h)
		}
		userAgent(t, h)
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should use apiKey and teamIdOrSlug for language model requests
	t.Run("apiKey and teamIdOrSlug for language model requests", func(t *testing.T) {
		h := tsgwLanguageHeaders(t, Config{APIKey: "vca_test-token", TeamIDOrSlug: "vercel", Headers: custom}, context.Background())
		if h.Get("Authorization") != "Bearer vca_test-token" || h.Get("Custom-Header") != "value" || h.Get("X-Vercel-Ai-Gateway-Team") != "vercel" || h.Get("Ai-Gateway-Protocol-Version") == "" || h.Get("Ai-Gateway-Auth-Method") != "api-key" {
			t.Fatalf("headers = %v", h)
		}
		userAgent(t, h)
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should use apiKey and teamIdOrSlug for non-language model requests
	t.Run("apiKey and teamIdOrSlug for non-language model requests", func(t *testing.T) {
		rt := &tsgwTransport{}
		p := tsgwNew(t, Config{APIKey: "vca_test-token", TeamIDOrSlug: "vercel"}, rt)
		m, err := p.ImageModel("openai/gpt-image-1")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer vca_test-token" || h.Get("X-Vercel-Ai-Gateway-Team") != "vercel" || h.Get("Ai-Gateway-Auth-Method") != "api-key" {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should pass teamIdOrSlug with URL-special characters as a header value
	t.Run("teamIdOrSlug with URL-special characters", func(t *testing.T) {
		h := tsgwLanguageHeaders(t, Config{APIKey: "vca_test-token", TeamIDOrSlug: "team-o'brien"}, context.Background())
		if h.Get("X-Vercel-Ai-Gateway-Team") != "team-o'brien" {
			t.Fatalf("team header = %q", h.Get("X-Vercel-Ai-Gateway-Team"))
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should omit team header for apiKey requests without teamIdOrSlug
	t.Run("no team header without teamIdOrSlug", func(t *testing.T) {
		h := tsgwLanguageHeaders(t, Config{APIKey: "vca_test-token"}, context.Background())
		if h.Get("Authorization") != "Bearer vca_test-token" {
			t.Fatalf("authorization = %q", h.Get("Authorization"))
		}
		if _, ok := h["X-Vercel-Ai-Gateway-Team"]; ok {
			t.Fatalf("team header present: %v", h)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > createGateway > should pass teamIdOrSlug with OIDC requests
	t.Run("teamIdOrSlug with OIDC requests", func(t *testing.T) {
		ctx := ContextWithVercelOIDCToken(context.Background(), "mock-oidc-token")
		h := tsgwLanguageHeaders(t, Config{TeamIDOrSlug: "vercel"}, ctx)
		if h.Get("Authorization") != "Bearer mock-oidc-token" || h.Get("X-Vercel-Ai-Gateway-Team") != "vercel" || h.Get("Ai-Gateway-Auth-Method") != "oidc" {
			t.Fatalf("headers = %v", h)
		}
	})
}

func TestTSPortProviderGetCredits(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getCredits method > should fetch credits successfully
	t.Run("fetch credits successfully", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"balance":"150.50","total_used":"75.25"}`}
		p := tsgwNew(t, Config{APIKey: "test-key"}, rt)
		c, err := p.GetCredits(context.Background())
		if err != nil || c.Balance != "150.50" || c.TotalUsed != "75.25" {
			t.Fatalf("credits = %+v, err = %v", c, err)
		}
		if got := rt.last(t).URL.String(); got != "https://ai-gateway.vercel.sh/v1/credits" {
			t.Fatalf("url = %s", got)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getCredits method > should pass teamIdOrSlug to the credits fetcher via the team header
	t.Run("team header", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"balance":"1","total_used":"0"}`}
		p := tsgwNew(t, Config{APIKey: "vca_test-token", TeamIDOrSlug: "vercel"}, rt)
		if _, err := p.GetCredits(context.Background()); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer vca_test-token" || h.Get("X-Vercel-Ai-Gateway-Team") != "vercel" {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getCredits method > should work with custom baseURL
	t.Run("custom baseURL", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"balance":"1","total_used":"0"}`}
		p := tsgwNew(t, Config{APIKey: "test-key", BaseURL: "https://custom-gateway.example.com/v4/ai"}, rt)
		if _, err := p.GetCredits(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := rt.last(t).URL.String(); got != "https://custom-gateway.example.com/v1/credits" {
			t.Fatalf("url = %s", got)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getCredits method > should work with OIDC authentication in getCredits
	t.Run("OIDC authentication", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"balance":"1","total_used":"0"}`}
		p := tsgwNew(t, Config{}, rt)
		c, err := p.GetCredits(ContextWithVercelOIDCToken(context.Background(), "oidc-token"))
		if err != nil || c == nil {
			t.Fatalf("credits = %v, err = %v", c, err)
		}
		if h := rt.last(t).Header; h.Get("Authorization") != "Bearer oidc-token" || h.Get("Ai-Gateway-Auth-Method") != "oidc" {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getCredits method > should include proper headers for credits request
	t.Run("headers", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"balance":"1","total_used":"0"}`}
		p := tsgwNew(t, Config{APIKey: "test-key", Headers: map[string]string{"custom-header": "custom-value"}}, rt)
		if _, err := p.GetCredits(context.Background()); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer test-key" || h.Get("Ai-Gateway-Protocol-Version") != "0.0.1" || h.Get("Ai-Gateway-Auth-Method") != "api-key" || h.Get("Custom-Header") != "custom-value" || !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-gateway/") {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getCredits method > should be available on the provider interface
	t.Run("available on the provider interface", func(t *testing.T) {
		// TS: expect(typeof provider.getCredits).toBe('function'); the Go check is a
		// runtime type assertion on a constructed provider value.
		p := tsgwNew(t, Config{APIKey: "test-key"}, &tsgwTransport{body: "{}"})
		if _, ok := any(p).(interface {
			GetCredits(context.Context) (*CreditsInfo, error)
		}); !ok {
			t.Fatalf("%T does not provide GetCredits", p)
		}
	})
}

func TestTSPortProviderGetSpendReport(t *testing.T) {
	params := SpendReportParams{StartDate: "2026-03-01", EndDate: "2026-03-25"}
	const body = `{"results":[{"day":"2026-03-01","total_cost":10.5}]}`
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getSpendReport method > should pass params through to GatewaySpendReport
	t.Run("params", func(t *testing.T) {
		rt := &tsgwTransport{body: body}
		p := tsgwNew(t, Config{APIKey: "test-key"}, rt)
		_, err := p.GetSpendReport(context.Background(), SpendReportParams{StartDate: "2026-03-01", EndDate: "2026-03-25", GroupBy: "model", DatePart: "day", UserID: "user-123", Model: "anthropic/claude-sonnet-4.6", Tags: []string{"production", "api"}})
		if err != nil {
			t.Fatal(err)
		}
		q := rt.last(t).URL.Query()
		want := url.Values{"start_date": {"2026-03-01"}, "end_date": {"2026-03-25"}, "group_by": {"model"}, "date_part": {"day"}, "user_id": {"user-123"}, "model": {"anthropic/claude-sonnet-4.6"}, "tags": {"production,api"}}
		for k, v := range want {
			if q.Get(k) != v[0] {
				t.Errorf("query %s = %q, want %q", k, q.Get(k), v[0])
			}
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getSpendReport method > should work with custom baseURL
	t.Run("custom baseURL", func(t *testing.T) {
		rt := &tsgwTransport{body: body}
		p := tsgwNew(t, Config{APIKey: "test-key", BaseURL: "https://custom-gateway.example.com/v4/ai"}, rt)
		if _, err := p.GetSpendReport(context.Background(), params); err != nil {
			t.Fatal(err)
		}
		if u := rt.last(t).URL; u.Host != "custom-gateway.example.com" || u.Path != "/v1/report" {
			t.Fatalf("url = %s", u)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getSpendReport method > should work with custom fetch function
	t.Run("custom fetch", func(t *testing.T) {
		rt := &tsgwTransport{body: body}
		p := tsgwNew(t, Config{APIKey: "test-key"}, rt)
		if _, err := p.GetSpendReport(context.Background(), params); err != nil {
			t.Fatal(err)
		}
		if len(rt.reqs) != 1 {
			t.Fatalf("requests through the custom client = %d", len(rt.reqs))
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getSpendReport method > should work with OIDC authentication in spend reports
	t.Run("OIDC authentication", func(t *testing.T) {
		rt := &tsgwTransport{body: body}
		p := tsgwNew(t, Config{}, rt)
		r, err := p.GetSpendReport(ContextWithVercelOIDCToken(context.Background(), "oidc-token"), params)
		if err != nil || r == nil {
			t.Fatalf("report = %v, err = %v", r, err)
		}
		if h := rt.last(t).Header; h.Get("Authorization") != "Bearer oidc-token" {
			t.Fatalf("authorization = %q", h.Get("Authorization"))
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getSpendReport method > should be available on the provider interface
	t.Run("available on the provider interface", func(t *testing.T) {
		// TS: expect(typeof provider.getSpendReport).toBe('function'); the Go check is a
		// runtime type assertion on a constructed provider value.
		p := tsgwNew(t, Config{APIKey: "test-key"}, &tsgwTransport{body: "{}"})
		if _, ok := any(p).(interface {
			GetSpendReport(context.Context, SpendReportParams) (*SpendReportResponse, error)
		}); !ok {
			t.Fatalf("%T does not provide GetSpendReport", p)
		}
	})
}

const tsgwGenerationBody = `{"data":{"id":"gen_test","model":"gpt-4","provider_name":"openai","finish_reason":"stop","total_cost":1.25,"upstream_inference_cost":1.1,"usage":1.25,"is_byok":false,"streamed":true,"created_at":"2024-01-01T00:00:00.000Z","native_tokens_prompt":100,"native_tokens_completion":50,"native_tokens_reasoning":0,"native_tokens_cached":0,"native_tokens_cache_creation":0,"latency":200,"generation_time":1500,"billable_web_search_calls":0}}`

func TestTSPortProviderGetGenerationInfo(t *testing.T) {
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getGenerationInfo method > should fetch generation info successfully
	t.Run("fetch generation info successfully", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwGenerationBody}
		p := tsgwNew(t, Config{APIKey: "test-key"}, rt)
		g, err := p.GetGenerationInfo(context.Background(), GenerationInfoParams{ID: "gen_test"})
		if err != nil || g == nil || g.ID != "gen_test" {
			t.Fatalf("info = %+v, err = %v", g, err)
		}
		if rt.last(t).URL.Query().Get("id") != "gen_test" {
			t.Fatalf("url = %s", rt.last(t).URL)
		}
	})
	// TS: packages/gateway/src/gateway-provider.test.ts :: GatewayProvider > getGenerationInfo method > should work with OIDC authentication in generation info
	t.Run("OIDC authentication", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwGenerationBody}
		p := tsgwNew(t, Config{}, rt)
		g, err := p.GetGenerationInfo(ContextWithVercelOIDCToken(context.Background(), "oidc-token"), GenerationInfoParams{ID: "gen_test"})
		if err != nil || g == nil || g.ID != "gen_test" {
			t.Fatalf("info = %+v, err = %v", g, err)
		}
		if h := rt.last(t).Header; h.Get("Authorization") != "Bearer oidc-token" {
			t.Fatalf("authorization = %q", h.Get("Authorization"))
		}
	})
}
