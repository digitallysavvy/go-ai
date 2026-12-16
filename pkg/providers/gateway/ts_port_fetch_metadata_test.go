package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ported from packages/gateway/src/gateway-fetch-metadata.test.ts. TS tests the
// GatewayFetchMetadata class with a fixed base URL https://api.example.com and
// a headers function; Go has the same two requests as Provider.GetAvailableModels
// (GET /config) and Provider.GetCredits (GET /v1/credits) on a provider built
// with that base URL, an API key and a fake transport. Where TS asserts the
// exact header set of the call (toEqual), the Go provider adds its own gateway
// headers (protocol version, auth method, user-agent) that the TS class does not
// add, so the headers TS sets are asserted with their values and the extra ones
// are not.

const tsgwMetaModel = `{"id":"model-1","name":"Model One","description":"A test model","pricing":{"input":"0.000001","output":"0.000002"},"specification":{"specificationVersion":"v4","provider":"test-provider","modelId":"model-1"}}`
const tsgwMetaModelNoPricing = `{"id":"model-2","name":"Model Two","specification":{"specificationVersion":"v4","provider":"test-provider","modelId":"model-2"}}`

func tsgwMetaProvider(t *testing.T, rt *tsgwTransport, apiKey string, headers map[string]string) *Provider {
	t.Helper()
	return tsgwNew(t, Config{APIKey: apiKey, BaseURL: "https://api.example.com", Headers: headers}, rt)
}

func tsgwModels(t *testing.T, body string) (*MetadataResponse, *tsgwTransport, error) {
	t.Helper()
	rt := &tsgwTransport{body: body}
	p := tsgwMetaProvider(t, rt, "test-token", nil)
	m, err := p.GetAvailableModels(context.Background())
	return m, rt, err
}

func tsgwModelsErr(t *testing.T, status int, body string) error {
	t.Helper()
	rt := &tsgwTransport{status: status, body: body}
	p := tsgwMetaProvider(t, rt, "test-token", nil)
	_, err := p.GetAvailableModels(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	return err
}

func TestTSPortFetchMetadataModels(t *testing.T) {
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should fetch available models from the correct endpoint
	t.Run("correct endpoint", func(t *testing.T) {
		m, rt, err := tsgwModels(t, `{"models":[`+tsgwMetaModel+`]}`)
		if err != nil {
			t.Fatal(err)
		}
		req := rt.last(t)
		if req.Method != http.MethodGet || req.URL.String() != "https://api.example.com/config" {
			t.Fatalf("request = %s %s", req.Method, req.URL)
		}
		if len(m.Models) != 1 || m.Models[0].ID != "model-1" || m.Models[0].Name != "Model One" || *m.Models[0].Description != "A test model" ||
			m.Models[0].Pricing.Input != "0.000001" || m.Models[0].Pricing.Output != "0.000002" ||
			m.Models[0].Specification != (ModelSpecification{SpecificationVersion: "v4", Provider: "test-provider", ModelID: "model-1"}) {
			t.Fatalf("models = %+v", m.Models)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle models with pricing information
	t.Run("pricing information", func(t *testing.T) {
		m, _, err := tsgwModels(t, `{"models":[`+tsgwMetaModel+`]}`)
		if err != nil || m.Models[0].Pricing == nil || *m.Models[0].Pricing != (ModelPricing{Input: "0.000001", Output: "0.000002"}) {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should map cache pricing fields to SDK names when present
	t.Run("cache pricing fields", func(t *testing.T) {
		body := `{"models":[{"id":"model-1","name":"Model One","description":"A test model","pricing":{"input":"0.000003","output":"0.000015","input_cache_read":"0.0000003","input_cache_write":"0.00000375"},"specification":{"specificationVersion":"v4","provider":"test-provider","modelId":"model-1"}}]}`
		m, _, err := tsgwModels(t, body)
		want := ModelPricing{Input: "0.000003", Output: "0.000015", CachedInputTokens: "0.0000003", CacheCreationInputTokens: "0.00000375"}
		if err != nil || m.Models[0].Pricing == nil || *m.Models[0].Pricing != want {
			t.Fatalf("pricing = %+v, err = %v", m.Models[0].Pricing, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle models without pricing information
	t.Run("without pricing", func(t *testing.T) {
		m, _, err := tsgwModels(t, `{"models":[`+tsgwMetaModelNoPricing+`]}`)
		if err != nil || len(m.Models) != 1 || m.Models[0].ID != "model-2" || m.Models[0].Name != "Model Two" || m.Models[0].Pricing != nil {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle mixed models with and without pricing
	t.Run("mixed pricing", func(t *testing.T) {
		m, _, err := tsgwModels(t, `{"models":[`+tsgwMetaModel+`,`+tsgwMetaModelNoPricing+`]}`)
		if err != nil || len(m.Models) != 2 || *m.Models[0].Pricing != (ModelPricing{Input: "0.000001", Output: "0.000002"}) || m.Models[1].Pricing != nil {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle models with description
	t.Run("description", func(t *testing.T) {
		body := strings.Replace(tsgwMetaModel, "A test model", "A powerful language model", 1)
		m, _, err := tsgwModels(t, `{"models":[`+body+`]}`)
		if err != nil || m.Models[0].Description == nil || *m.Models[0].Description != "A powerful language model" {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should accept top-level modelType when present
	t.Run("top-level modelType", func(t *testing.T) {
		body := strings.Replace(tsgwMetaModel, `"id":"model-1"`, `"id":"model-1","modelType":"language"`, 1)
		m, _, err := tsgwModels(t, `{"models":[`+body+`]}`)
		if err != nil || m.Models[0].ModelType != "language" {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should filter out models with unknown modelType values
	t.Run("unknown modelType filtered", func(t *testing.T) {
		body := `{"models":[{"id":"model-unknown-type","name":"Unknown Type Model","specification":{"specificationVersion":"v4","provider":"test-provider","modelId":"model-unknown-type"},"modelType":"some-future-type"}]}`
		m, _, err := tsgwModels(t, body)
		if err != nil || len(m.Models) != 0 {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should preserve all known modelType values
	t.Run("all known modelType values", func(t *testing.T) {
		types := []string{"embedding", "decision", "evaluation", "extraction", "image", "language", "realtime", "reranking", "speech", "transcription", "video"}
		var parts []string
		for _, ty := range types {
			parts = append(parts, `{"id":"model-`+ty+`","name":"Model `+ty+`","specification":{"specificationVersion":"v4","provider":"test-provider","modelId":"model-`+ty+`"},"modelType":"`+ty+`"}`)
		}
		m, _, err := tsgwModels(t, `{"models":[`+strings.Join(parts, ",")+`]}`)
		if err != nil || len(m.Models) != len(types) {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
		for i, ty := range types {
			if m.Models[i].ModelType != ty {
				t.Errorf("model %d modelType = %q, want %q", i, m.Models[i].ModelType, ty)
			}
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should keep known models and filter unknown from mixed response
	t.Run("mixed known and unknown", func(t *testing.T) {
		known := strings.Replace(tsgwMetaModel, `"id":"model-1"`, `"id":"model-1","modelType":"language"`, 1)
		future := `{"id":"model-future","name":"Future Model","specification":{"specificationVersion":"v4","provider":"test-provider","modelId":"model-future"},"modelType":"hologram"}`
		m, _, err := tsgwModels(t, `{"models":[`+known+`,`+future+`]}`)
		if err != nil || len(m.Models) != 1 || m.Models[0].ModelType != "language" {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should pass headers correctly
	t.Run("headers", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"models":[]}`}
		p := tsgwMetaProvider(t, rt, "custom-token", map[string]string{"Custom-Header": "custom-value"})
		if _, err := p.GetAvailableModels(context.Background()); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer custom-token" || h.Get("Custom-Header") != "custom-value" {
			t.Fatalf("headers = %v", h)
		}
	})
	authErr := func(t *testing.T, status int, body string) *gatewayerrors.GatewayAuthenticationError {
		t.Helper()
		err := tsgwModelsErr(t, status, body)
		var a *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &a) {
			t.Fatalf("error %T is not a GatewayAuthenticationError: %v", err, err)
		}
		return a
	}
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle API errors
	t.Run("API errors", func(t *testing.T) {
		a := authErr(t, 401, `{"error":{"message":"Unauthorized","type":"authentication_error"}}`)
		if !strings.Contains(a.Error(), "No authentication provided") || a.GetType() != "authentication_error" || a.GetStatusCode() != 401 {
			t.Fatalf("error = %q %q %d", a.Error(), a.GetType(), a.GetStatusCode())
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should convert API call errors to Gateway errors
	t.Run("API call error converted", func(t *testing.T) {
		a := authErr(t, 403, `{"error":{"message":"Forbidden access","type":"authentication_error"}}`)
		if !strings.Contains(a.Error(), "No authentication provided") || a.GetType() != "authentication_error" || a.GetStatusCode() != 403 {
			t.Fatalf("error = %q %q %d", a.Error(), a.GetType(), a.GetStatusCode())
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle malformed JSON error responses
	t.Run("malformed JSON error response", func(t *testing.T) {
		err := tsgwModelsErr(t, 500, "{ invalid json")
		var re *gatewayerrors.GatewayResponseError
		if !errors.As(err, &re) || re.GetStatusCode() != 500 || re.GetType() != "response_error" {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle malformed response data
	t.Run("malformed response data", func(t *testing.T) {
		if _, _, err := tsgwModels(t, `{"invalid":"response"}`); err == nil {
			t.Fatal("expected an error")
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should reject models with invalid pricing format
	t.Run("invalid pricing format", func(t *testing.T) {
		body := `{"models":[{"id":"model-1","name":"Model One","pricing":{"input":123,"output":"0.000002"},"specification":{"specificationVersion":"v4","provider":"test-provider","modelId":"model-1"}}]}`
		if _, _, err := tsgwModels(t, body); err == nil {
			t.Fatal("expected an error")
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle various server error types
	t.Run("rate limit", func(t *testing.T) {
		err := tsgwModelsErr(t, 429, `{"error":{"message":"Rate limit exceeded","type":"rate_limit_exceeded"}}`)
		var re *gatewayerrors.GatewayRateLimitError
		if !errors.As(err, &re) || re.Error() != "Rate limit exceeded" || re.GetType() != "rate_limit_exceeded" || re.GetStatusCode() != 429 {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle internal server errors
	t.Run("internal server error", func(t *testing.T) {
		err := tsgwModelsErr(t, 500, `{"error":{"message":"Database connection failed","type":"internal_server_error"}}`)
		var se *gatewayerrors.GatewayInternalServerError
		if !errors.As(err, &se) || se.Error() != "Database connection failed" || se.GetType() != "internal_server_error" || se.GetStatusCode() != 500 {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should preserve error cause chain
	t.Run("error cause chain", func(t *testing.T) {
		a := authErr(t, 401, `{"error":{"message":"Token expired","type":"authentication_error"}}`)
		if errors.Unwrap(a) == nil {
			t.Fatal("cause is nil")
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should use custom fetch function when provided
	t.Run("custom fetch", func(t *testing.T) {
		body := `{"models":[{"id":"custom-model-1","name":"Custom Model One","description":"Custom model description","pricing":{"input":"0.000005","output":"0.000010"},"specification":{"specificationVersion":"v4","provider":"custom-provider","modelId":"custom-model-1"}}]}`
		m, rt, err := tsgwModels(t, body)
		if err != nil || len(rt.reqs) != 1 || len(m.Models) != 1 || m.Models[0].ID != "custom-model-1" || m.Models[0].Pricing.Output != "0.000010" || m.Models[0].Specification.Provider != "custom-provider" {
			t.Fatalf("models = %+v, err = %v, calls = %d", m, err, len(rt.reqs))
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getAvailableModels > should handle empty response
	t.Run("empty response", func(t *testing.T) {
		m, _, err := tsgwModels(t, `{"models":[]}`)
		if err != nil || len(m.Models) != 0 {
			t.Fatalf("models = %+v, err = %v", m, err)
		}
	})
}

func tsgwCredits(t *testing.T, status int, body string, headers map[string]string) (*CreditsInfo, *tsgwTransport, error) {
	t.Helper()
	rt := &tsgwTransport{status: status, body: body}
	p := tsgwMetaProvider(t, rt, "test-token", headers)
	c, err := p.GetCredits(context.Background())
	return c, rt, err
}

func TestTSPortFetchMetadataCredits(t *testing.T) {
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should fetch credits from the correct endpoint
	t.Run("correct endpoint", func(t *testing.T) {
		c, _, err := tsgwCredits(t, 200, `{"balance":"150.50","total_used":"75.25"}`, nil)
		if err != nil || c.Balance != "150.50" || c.TotalUsed != "75.25" {
			t.Fatalf("credits = %+v, err = %v", c, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should pass headers correctly to credits endpoint
	t.Run("headers", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"balance":"100.00","total_used":"50.00"}`}
		p := tsgwMetaProvider(t, rt, "custom-token", map[string]string{"Custom-Header": "custom-value"})
		c, err := p.GetCredits(context.Background())
		h := rt.last(t).Header
		if err != nil || c.Balance != "100.00" || c.TotalUsed != "50.00" || h.Get("Authorization") != "Bearer custom-token" || h.Get("Custom-Header") != "custom-value" {
			t.Fatalf("credits = %+v, err = %v, headers = %v", c, err, h)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should not add team query parameters without a team header
	t.Run("no team query without team header", func(t *testing.T) {
		_, rt, err := tsgwCredits(t, 200, `{"balance":"1.00","total_used":"0.00"}`, nil)
		if err != nil || rt.last(t).URL.String() != "https://api.example.com/v1/credits" {
			t.Fatalf("err = %v, url = %v", err, rt.reqs)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should forward a team ID from the team header as the teamId query parameter
	t.Run("team ID query", func(t *testing.T) {
		_, rt, err := tsgwCredits(t, 200, `{"balance":"1.00","total_used":"0.00"}`, map[string]string{"x-vercel-ai-gateway-team": "team_123"})
		req := rt.last(t)
		if err != nil || req.URL.String() != "https://api.example.com/v1/credits?teamId=team_123" || req.Header.Get("x-vercel-ai-gateway-team") != "team_123" {
			t.Fatalf("err = %v, url = %s, header = %q", err, req.URL, req.Header.Get("x-vercel-ai-gateway-team"))
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should forward a team slug from the team header as the slug query parameter
	t.Run("team slug query", func(t *testing.T) {
		_, rt, err := tsgwCredits(t, 200, `{"balance":"1.00","total_used":"0.00"}`, map[string]string{"X-Vercel-AI-Gateway-Team": "team-o'brien"})
		u := rt.last(t).URL
		if err != nil || u.Path != "/v1/credits" || u.Query().Get("slug") != "team-o'brien" || u.Query().Has("teamId") {
			t.Fatalf("err = %v, url = %s", err, u)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should handle API errors for credits endpoint
	t.Run("API errors", func(t *testing.T) {
		_, _, err := tsgwCredits(t, 401, `{"error":{"type":"authentication_error","message":"Invalid API key"}}`, nil)
		var a *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &a) {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should handle rate limit errors for credits endpoint
	t.Run("rate limit", func(t *testing.T) {
		_, _, err := tsgwCredits(t, 429, `{"error":{"type":"rate_limit_exceeded","message":"Rate limit exceeded"}}`, nil)
		var re *gatewayerrors.GatewayRateLimitError
		if !errors.As(err, &re) {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should handle internal server errors for credits endpoint
	t.Run("internal server error", func(t *testing.T) {
		_, _, err := tsgwCredits(t, 500, `{"error":{"type":"internal_server_error","message":"Database unavailable"}}`, nil)
		var se *gatewayerrors.GatewayInternalServerError
		if !errors.As(err, &se) {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should handle malformed credits response
	t.Run("malformed credits response", func(t *testing.T) {
		c, _, err := tsgwCredits(t, 200, `{"balance":"not-a-number","total_used":"75.25"}`, nil)
		if err != nil || c.Balance != "not-a-number" || c.TotalUsed != "75.25" {
			t.Fatalf("credits = %+v, err = %v", c, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should use custom fetch function when provided
	t.Run("custom fetch", func(t *testing.T) {
		c, rt, err := tsgwCredits(t, 200, `{"balance":"200.00","total_used":"100.50"}`, nil)
		req := rt.last(t)
		if err != nil || c.Balance != "200.00" || c.TotalUsed != "100.50" || req.Method != http.MethodGet || req.URL.String() != "https://api.example.com/v1/credits" || req.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("credits = %+v, err = %v, request = %s %s", c, err, req.Method, req.URL)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should convert API call errors to Gateway errors
	t.Run("API call error converted", func(t *testing.T) {
		_, _, err := tsgwCredits(t, 403, `{"error":{"message":"Forbidden access","type":"authentication_error"}}`, nil)
		var a *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &a) || a.GetType() != "authentication_error" || a.GetStatusCode() != 403 || !strings.Contains(a.Error(), "No authentication provided") {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should handle malformed JSON error responses
	t.Run("malformed JSON error response", func(t *testing.T) {
		_, _, err := tsgwCredits(t, 500, "{ invalid json", nil)
		var re *gatewayerrors.GatewayResponseError
		if !errors.As(err, &re) || re.GetStatusCode() != 500 || re.GetType() != "response_error" {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should preserve error cause chain
	t.Run("error cause chain", func(t *testing.T) {
		_, _, err := tsgwCredits(t, 401, `{"error":{"message":"Token expired","type":"authentication_error"}}`, nil)
		var a *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &a) || errors.Unwrap(a) == nil {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-fetch-metadata.test.ts :: GatewayFetchMetadata > getCredits > should handle empty response
	t.Run("empty response", func(t *testing.T) {
		c, _, err := tsgwCredits(t, 200, `{"balance":"0.00","total_used":"0.00"}`, nil)
		if err != nil || c.Balance != "0.00" || c.TotalUsed != "0.00" {
			t.Fatalf("credits = %+v, err = %v", c, err)
		}
	})
}
