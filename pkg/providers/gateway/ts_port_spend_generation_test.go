package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ported from packages/gateway/src/gateway-spend-report.test.ts and
// gateway-generation-info.test.ts. TS calls the fetcher classes with a headers
// function; Go reaches the same code through Provider.GetSpendReport /
// GetGenerationInfo over base URL https://api.example.com and a fake
// transport. Go idiom differences: an unset optional field is its zero value
// (or a nil pointer for the generation-info costs) instead of an absent key,
// and where TS pins the exact header set (toEqual) Go also sends its gateway
// headers, so the TS-set headers are asserted with values, extras not asserted
// absent.

const tsgwSpendBase = "https://api.example.com"

func tsgwFetcher(t *testing.T, rt *tsgwTransport, headers map[string]string) *Provider {
	t.Helper()
	return tsgwNew(t, Config{BaseURL: tsgwSpendBase, APIKey: "test-token", Headers: headers}, rt)
}

func tsgwSpendReq(t *testing.T, rt *tsgwTransport, params SpendReportParams) (*SpendReportResponse, error) {
	t.Helper()
	return tsgwFetcher(t, rt, nil).GetSpendReport(context.Background(), params)
}

func TestTSPortSpendReport(t *testing.T) {
	base := SpendReportParams{StartDate: "2026-03-01", EndDate: "2026-03-25"}
	empty := `{"results":[]}`
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should fetch from the correct endpoint with required params
	t.Run("correct endpoint with required params", func(t *testing.T) {
		rt := &tsgwTransport{body: empty}
		if _, err := tsgwSpendReq(t, rt, base); err != nil {
			t.Fatal(err)
		}
		r := rt.last(t)
		if r.Method != http.MethodGet || r.URL.Path != "/v1/report" || r.URL.Query().Get("start_date") != "2026-03-01" || r.URL.Query().Get("end_date") != "2026-03-25" {
			t.Fatalf("request = %s %s", r.Method, r.URL)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should serialize all optional query params
	t.Run("serialize all optional query params", func(t *testing.T) {
		rt := &tsgwTransport{body: empty}
		p := base
		p.GroupBy, p.DatePart, p.UserID, p.Model, p.Provider, p.CredentialType, p.Tags = "model", "hour", "user_123", "anthropic/claude-sonnet-4.5", "anthropic", "byok", []string{"production", "api"}
		if _, err := tsgwSpendReq(t, rt, p); err != nil {
			t.Fatal(err)
		}
		q := rt.last(t).URL.Query()
		for k, v := range map[string]string{"group_by": "model", "date_part": "hour", "user_id": "user_123", "model": "anthropic/claude-sonnet-4.5", "provider": "anthropic", "credential_type": "byok", "tags": "production,api"} {
			if q.Get(k) != v {
				t.Errorf("%s = %q, want %q", k, q.Get(k), v)
			}
		}
	})
	noOptional := func(t *testing.T, p SpendReportParams) {
		rt := &tsgwTransport{body: empty}
		if _, err := tsgwSpendReq(t, rt, p); err != nil {
			t.Fatal(err)
		}
		q := rt.last(t).URL.Query()
		for _, k := range []string{"group_by", "date_part", "user_id", "model", "provider", "credential_type", "tags"} {
			if q.Has(k) {
				t.Errorf("query has %s", k)
			}
		}
	}
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should not include optional params when not provided
	t.Run("no optional params when not provided", func(t *testing.T) { noOptional(t, base) })
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should not include tags when array is empty
	t.Run("no tags when array is empty", func(t *testing.T) {
		p := base
		p.Tags = []string{}
		rt := &tsgwTransport{body: empty}
		if _, err := tsgwSpendReq(t, rt, p); err != nil {
			t.Fatal(err)
		}
		if rt.last(t).URL.Query().Has("tags") {
			t.Fatal("tags present")
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should transform snake_case response fields to camelCase
	t.Run("snake_case response fields to camelCase", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"results":[{"day":"2026-03-01","total_cost":12.5,"market_cost":11.0,"input_tokens":50000,"output_tokens":10000,"cached_input_tokens":5000,"cache_creation_input_tokens":2000,"reasoning_tokens":1000,"request_count":42}]}`}
		r, err := tsgwSpendReq(t, rt, SpendReportParams{StartDate: "2026-03-01", EndDate: "2026-03-01"})
		want := SpendReportRow{Day: "2026-03-01", TotalCost: 12.5, MarketCost: 11.0, InputTokens: 50000, OutputTokens: 10000, CachedInputTokens: 5000, CacheCreationInputTokens: 2000, ReasoningTokens: 1000, RequestCount: 42}
		if err != nil || len(r.Results) != 1 || r.Results[0] != want {
			t.Fatalf("row = %+v, err = %v", r, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should transform credential_type to credentialType in response
	t.Run("credential_type to credentialType", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"results":[{"credential_type":"byok","total_cost":5.0}]}`}
		p := base
		p.GroupBy = "credential_type"
		r, err := tsgwSpendReq(t, rt, p)
		// "credential_type in result" being false has no Go form: the struct has only the camelCase field.
		if err != nil || len(r.Results) != 1 || r.Results[0] != (SpendReportRow{CredentialType: "byok", TotalCost: 5.0}) {
			t.Fatalf("row = %+v, err = %v", r, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should handle groupBy model response
	t.Run("groupBy model response", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"results":[{"model":"anthropic/claude-sonnet-4.5","total_cost":10.0,"request_count":100},{"model":"openai/gpt-4o","total_cost":8.0,"request_count":50}]}`}
		p := base
		p.GroupBy = "model"
		r, err := tsgwSpendReq(t, rt, p)
		if err != nil || len(r.Results) != 2 || r.Results[0].Model != "anthropic/claude-sonnet-4.5" || r.Results[1].Model != "openai/gpt-4o" {
			t.Fatalf("results = %+v, err = %v", r, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should handle empty results
	t.Run("empty results", func(t *testing.T) {
		r, err := tsgwSpendReq(t, &tsgwTransport{body: empty}, base)
		if err != nil || len(r.Results) != 0 {
			t.Fatalf("results = %+v, err = %v", r, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should omit optional metric fields when not present
	t.Run("omit optional metric fields", func(t *testing.T) {
		r, err := tsgwSpendReq(t, &tsgwTransport{body: `{"results":[{"day":"2026-03-01","total_cost":1.5}]}`}, SpendReportParams{StartDate: "2026-03-01", EndDate: "2026-03-01"})
		// absent keys are zero values in Go ('marketCost' in result is false -> MarketCost == 0).
		if err != nil || len(r.Results) != 1 || r.Results[0] != (SpendReportRow{Day: "2026-03-01", TotalCost: 1.5}) {
			t.Fatalf("row = %+v, err = %v", r, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should pass headers correctly
	t.Run("pass headers correctly", func(t *testing.T) {
		rt := &tsgwTransport{body: empty}
		p := tsgwNew(t, Config{BaseURL: tsgwSpendBase, APIKey: "custom-token", Headers: map[string]string{"Custom-Header": "custom-value"}}, rt)
		if _, err := p.GetSpendReport(context.Background(), base); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer custom-token" || h.Get("Custom-Header") != "custom-value" {
			t.Fatalf("headers = %v", h)
		}
	})
	errCase := func(t *testing.T, status int, body string) error {
		t.Helper()
		_, err := tsgwSpendReq(t, &tsgwTransport{status: status, body: body}, base)
		if err == nil {
			t.Fatal("expected an error")
		}
		return err
	}
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should handle 401 authentication errors
	t.Run("401 authentication errors", func(t *testing.T) {
		err := errCase(t, 401, `{"error":{"message":"Unauthorized","type":"authentication_error"}}`)
		var ae *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &ae) || ae.GetStatusCode() != 401 {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should handle 429 rate limit errors
	t.Run("429 rate limit errors", func(t *testing.T) {
		err := errCase(t, 429, `{"error":{"message":"Rate limit exceeded","type":"rate_limit_exceeded"}}`)
		var re *gatewayerrors.GatewayRateLimitError
		if !errors.As(err, &re) {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should handle 500 internal server errors
	t.Run("500 internal server errors", func(t *testing.T) {
		err := errCase(t, 500, `{"error":{"message":"Internal server error","type":"internal_server_error"}}`)
		var ie *gatewayerrors.GatewayInternalServerError
		if !errors.As(err, &ie) {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should handle malformed JSON error responses
	t.Run("malformed JSON error responses", func(t *testing.T) {
		err := errCase(t, 500, `{ invalid json`)
		var re *gatewayerrors.GatewayResponseError
		if !errors.As(err, &re) || re.GetStatusCode() != 500 {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-spend-report.test.ts :: GatewaySpendReport > getSpendReport > should use custom fetch function when provided
	t.Run("custom fetch function", func(t *testing.T) {
		rt := &tsgwTransport{body: `{"results":[{"day":"2026-03-01","total_cost":5.0}]}`}
		r, err := tsgwSpendReq(t, rt, SpendReportParams{StartDate: "2026-03-01", EndDate: "2026-03-01"})
		if err != nil || len(rt.reqs) != 1 || r.Results[0].TotalCost != 5.0 {
			t.Fatalf("results = %+v, err = %v, calls = %d", r, err, len(rt.reqs))
		}
	})
}

func tsgwGenBody(patch func(string) string) string {
	b := `{"data":{"id":"gen_01ARZ3NDEKTSV4RRFFQ69G5FAV","total_cost":0.00123,"market_cost":0.0011,"surcharge_cost":0.00013,"gateway_cost":0.00123,"upstream_inference_cost":0.0011,"usage":0.00123,"created_at":"2024-01-01T00:00:00.000Z","model":"gpt-4","is_byok":false,"provider_name":"openai","streamed":true,"finish_reason":"stop","latency":200,"generation_time":1500,"native_tokens_prompt":100,"native_tokens_completion":50,"native_tokens_reasoning":0,"native_tokens_cached":0,"native_tokens_cache_creation":0,"billable_web_search_calls":0}}`
	if patch != nil {
		b = patch(b)
	}
	return b
}

const tsgwGenID = "gen_01ARZ3NDEKTSV4RRFFQ69G5FAV"

func TestTSPortGenerationInfo(t *testing.T) {
	get := func(t *testing.T, rt *tsgwTransport) (*GenerationInfo, error) {
		t.Helper()
		return tsgwFetcher(t, rt, nil).GetGenerationInfo(context.Background(), GenerationInfoParams{ID: tsgwGenID})
	}
	f := func(v float64) *float64 { return &v }
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should fetch from the correct endpoint with generation ID
	t.Run("correct endpoint with generation ID", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwGenBody(nil)}
		if _, err := get(t, rt); err != nil {
			t.Fatal(err)
		}
		r := rt.last(t)
		if r.Method != http.MethodGet || r.URL.Path != "/v1/generation" || r.URL.Query().Get("id") != tsgwGenID {
			t.Fatalf("request = %s %s", r.Method, r.URL)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should transform snake_case response fields to camelCase
	t.Run("snake_case response fields to camelCase", func(t *testing.T) {
		g, err := get(t, &tsgwTransport{body: tsgwGenBody(nil)})
		want := GenerationInfo{ID: tsgwGenID, TotalCost: 0.00123, MarketCost: f(0.0011), SurchargeCost: f(0.00013), GatewayCost: f(0.00123), UpstreamInferenceCost: 0.0011, Usage: 0.00123,
			CreatedAt: "2024-01-01T00:00:00.000Z", Model: "gpt-4", IsByok: false, ProviderName: "openai", Streamed: true, FinishReason: "stop", Latency: 200, GenerationTime: 1500,
			PromptTokens: 100, CompletionTokens: 50, ReasoningTokens: 0, CachedTokens: 0, CacheCreationTokens: 0, BillableWebSearchCalls: 0}
		if err != nil || g == nil || g.ID != want.ID || g.TotalCost != want.TotalCost || *g.MarketCost != *want.MarketCost || *g.SurchargeCost != *want.SurchargeCost || *g.GatewayCost != *want.GatewayCost ||
			g.UpstreamInferenceCost != want.UpstreamInferenceCost || g.Usage != want.Usage || g.CreatedAt != want.CreatedAt || g.Model != want.Model || g.IsByok != want.IsByok || g.ProviderName != want.ProviderName ||
			g.Streamed != want.Streamed || g.FinishReason != want.FinishReason || g.Latency != want.Latency || g.GenerationTime != want.GenerationTime || g.PromptTokens != want.PromptTokens ||
			g.CompletionTokens != want.CompletionTokens || g.ReasoningTokens != want.ReasoningTokens || g.CachedTokens != want.CachedTokens || g.CacheCreationTokens != want.CacheCreationTokens || g.BillableWebSearchCalls != want.BillableWebSearchCalls {
			t.Fatalf("info = %+v, err = %v", g, err)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should unwrap the data envelope
	t.Run("unwrap the data envelope", func(t *testing.T) {
		// The result is the *GenerationInfo itself (no `data` wrapper type exists); id is the inner id.
		g, err := get(t, &tsgwTransport{body: tsgwGenBody(nil)})
		if err != nil || g.ID != tsgwGenID {
			t.Fatalf("info = %+v, err = %v", g, err)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should not have snake_case fields in result
	t.Run("no snake_case fields in result", func(t *testing.T) {
		// 'x in result' is a JS key probe; Go's GenerationInfo has only camelCase json names, checked on its JSON form.
		g, err := get(t, &tsgwTransport{body: tsgwGenBody(nil)})
		if err != nil {
			t.Fatal(err)
		}
		b := mustJSON(t, g)
		for _, k := range []string{"total_cost", "market_cost", "surcharge_cost", "gateway_cost", "is_byok", "provider_name", "created_at", "generation_time", "finish_reason"} {
			if strings.Contains(b, `"`+k+`"`) {
				t.Errorf("result has %s: %s", k, b)
			}
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should pass headers correctly
	t.Run("pass headers correctly", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwGenBody(nil)}
		p := tsgwNew(t, Config{BaseURL: tsgwSpendBase, APIKey: "custom-token", Headers: map[string]string{"Custom-Header": "custom-value"}}, rt)
		if _, err := p.GetGenerationInfo(context.Background(), GenerationInfoParams{ID: tsgwGenID}); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer custom-token" || h.Get("Custom-Header") != "custom-value" {
			t.Fatalf("headers = %v", h)
		}
	})
	errCase := func(t *testing.T, status int, body string) error {
		t.Helper()
		_, err := get(t, &tsgwTransport{status: status, body: body})
		if err == nil {
			t.Fatal("expected an error")
		}
		return err
	}
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should handle 401 authentication errors
	t.Run("401 authentication errors", func(t *testing.T) {
		err := errCase(t, 401, `{"error":{"message":"Unauthorized","type":"authentication_error"}}`)
		var ae *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &ae) || ae.GetStatusCode() != 401 {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should handle 500 internal server errors
	t.Run("500 internal server errors", func(t *testing.T) {
		err := errCase(t, 500, `{"error":{"message":"Failed to retrieve usage data","type":"internal_server_error"}}`)
		var ie *gatewayerrors.GatewayInternalServerError
		if !errors.As(err, &ie) {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should handle malformed JSON error responses
	t.Run("malformed JSON error responses", func(t *testing.T) {
		err := errCase(t, 500, `{ invalid json`)
		var re *gatewayerrors.GatewayResponseError
		if !errors.As(err, &re) || re.GetStatusCode() != 500 {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should use custom fetch function when provided
	t.Run("custom fetch function", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwGenBody(nil)}
		g, err := get(t, rt)
		if err != nil || len(rt.reqs) != 1 || g.TotalCost != 0.00123 || g.Model != "gpt-4" {
			t.Fatalf("info = %+v, err = %v", g, err)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should encode special characters in generation ID
	t.Run("encode special characters in generation ID", func(t *testing.T) {
		// The TS case sends the plain id (no special characters) and reads it back from the query; same input here.
		rt := &tsgwTransport{body: tsgwGenBody(nil)}
		if _, err := get(t, rt); err != nil {
			t.Fatal(err)
		}
		if got := rt.last(t).URL.Query().Get("id"); got != tsgwGenID {
			t.Fatalf("id = %q", got)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should handle BYOK generation response
	t.Run("BYOK generation response", func(t *testing.T) {
		body := tsgwGenBody(func(b string) string {
			b = strings.Replace(b, `"is_byok":false`, `"is_byok":true`, 1)
			b = strings.Replace(b, `"upstream_inference_cost":0.0011`, `"upstream_inference_cost":0.0009`, 1)
			b = strings.Replace(b, `"provider_name":"openai"`, `"provider_name":"anthropic"`, 1)
			return strings.Replace(b, `"model":"gpt-4"`, `"model":"claude-sonnet-4"`, 1)
		})
		g, err := get(t, &tsgwTransport{body: body})
		if err != nil || !g.IsByok || g.UpstreamInferenceCost != 0.0009 || g.ProviderName != "anthropic" {
			t.Fatalf("info = %+v, err = %v", g, err)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should accept an unavailable cost breakdown (%s)
	t.Run("unavailable cost breakdown", func(t *testing.T) {
		// it.each [undefined, null]: undefined drops the keys, null sends JSON null; both give nil pointers.
		for name, patch := range map[string]func(string) string{
			"undefined": func(b string) string {
				for _, k := range []string{`"market_cost":0.0011,`, `"surcharge_cost":0.00013,`, `"gateway_cost":0.00123,`} {
					b = strings.Replace(b, k, "", 1)
				}
				return b
			},
			"null": func(b string) string {
				b = strings.Replace(b, `"market_cost":0.0011`, `"market_cost":null`, 1)
				b = strings.Replace(b, `"surcharge_cost":0.00013`, `"surcharge_cost":null`, 1)
				return strings.Replace(b, `"gateway_cost":0.00123`, `"gateway_cost":null`, 1)
			}} {
			t.Run(name, func(t *testing.T) {
				g, err := get(t, &tsgwTransport{body: tsgwGenBody(patch)})
				if err != nil || g.TotalCost != 0.00123 || g.MarketCost != nil || g.SurchargeCost != nil || g.GatewayCost != nil {
					t.Fatalf("info = %+v, err = %v", g, err)
				}
			})
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should preserve zero cost values
	t.Run("preserve zero cost values", func(t *testing.T) {
		g, err := get(t, &tsgwTransport{body: tsgwGenBody(func(b string) string {
			b = strings.Replace(b, `"market_cost":0.0011`, `"market_cost":0`, 1)
			b = strings.Replace(b, `"surcharge_cost":0.00013`, `"surcharge_cost":0`, 1)
			return strings.Replace(b, `"gateway_cost":0.00123`, `"gateway_cost":0`, 1)
		})})
		if err != nil || g.MarketCost == nil || *g.MarketCost != 0 || g.SurchargeCost == nil || *g.SurchargeCost != 0 || g.GatewayCost == nil || *g.GatewayCost != 0 {
			t.Fatalf("info = %+v, err = %v", g, err)
		}
	})
	// TS: packages/gateway/src/gateway-generation-info.test.ts :: GatewayGenerationInfoFetcher > getGenerationInfo > should omit unavailable marketCost (%s)
	t.Run("omit unavailable marketCost", func(t *testing.T) {
		for name, patch := range map[string]func(string) string{
			"undefined": func(b string) string { return strings.Replace(b, `"market_cost":0.0011,`, "", 1) },
			"null":      func(b string) string { return strings.Replace(b, `"market_cost":0.0011`, `"market_cost":null`, 1) },
		} {
			t.Run(name, func(t *testing.T) {
				g, err := get(t, &tsgwTransport{body: tsgwGenBody(patch)})
				if err != nil || g.MarketCost != nil || g.SurchargeCost == nil || *g.SurchargeCost != 0.00013 || g.GatewayCost == nil || *g.GatewayCost != 0.00123 {
					t.Fatalf("info = %+v, err = %v", g, err)
				}
			})
		}
	})
}

func mustJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
