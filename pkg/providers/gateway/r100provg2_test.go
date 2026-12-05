package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS GatewayFetchMetadata (getAvailableModels, getCredits), getSpendReport and
// getGenerationInfo each call asGatewayError(error) with no auth method, and
// the provider-level wrapper returns that GatewayError unchanged: a 401
// authentication_error always reads "No authentication provided", even with an
// API key configured (gateway-fetch-metadata.ts:55, :95).
func TestR100provg2OriginAndMetadataAuthErrorHasNoAuthMethod(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Unauthorized","type":"authentication_error"}}`))
	}))
	defer srv.Close()
	p, err := New(Config{APIKey: "k", BaseURL: srv.URL + "/v4/ai"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const want = "AI Gateway authentication failed: No authentication provided."
	_, err = p.GetAvailableModels(ctx)
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("getAvailableModels: %v", err)
	}
	_, err = p.GetCredits(ctx)
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("getCredits: %v", err)
	}
	_, err = p.GetGenerationInfo(ctx, GenerationInfoParams{ID: "gen_1"})
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("getGenerationInfo: %v", err)
	}
	_, err = p.GetSpendReport(ctx, SpendReportParams{StartDate: "2026-01-01", EndDate: "2026-01-02"})
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("getSpendReport: %v", err)
	}
}

// TS getServerWebSocketConfig: removeUndefinedEntries(await getHeaders()) keeps
// an empty-string header.
func TestR100provg2ServerConnectionKeepsEmptyHeaderValue(t *testing.T) {
	p, err := New(Config{APIKey: "k", Headers: map[string]string{"X-Empty": ""}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := p.ExperimentalRealtime("openai/gpt-realtime-2").GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	v, ok := cfg.Headers["x-empty"]
	if !ok || v != "" {
		t.Fatalf("headers %v: x-empty missing", cfg.Headers)
	}
}

// TS getServerWebSocketConfig builds the URL before awaiting getHeaders(), for
// the realtime and the Live model alike: with an invalid base URL and no
// credential the URL error comes first.
func TestR100provg2ServerConnectionURLErrorBeforeCredentialError(t *testing.T) {
	t.Setenv("AI_GATEWAY_API_KEY", "")
	t.Setenv("VERCEL_OIDC_TOKEN", "")
	t.Setenv("VERCEL_OIDC_TOKEN_FILE", "")
	p, err := New(Config{BaseURL: "http://[bad"})
	if err != nil {
		t.Fatal(err)
	}
	for name, get := range map[string]func(context.Context, provider.RealtimeServerConnectionOptions) (provider.WebSocketConfig, error){
		"realtime": p.ExperimentalRealtime("m").GetServerConnection,
		"live":     p.ExperimentalLive("m").GetServerConnection,
	} {
		_, err := get(context.Background(), provider.RealtimeServerConnectionOptions{})
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		if strings.Contains(err.Error(), "authentication") {
			t.Errorf("%s: got the credential error %v, TS throws the URL error first", name, err)
		}
	}
}

// TS gateway-decision-model.test.ts 'forwards reasoning when supplied: %s'
// (every level) and 'should include o11y headers'.
func TestR100provg2DecisionForwardsEveryReasoningLevelAndO11yHeaders(t *testing.T) {
	t.Setenv("VERCEL_DEPLOYMENT_ID", "deployment-1")
	t.Setenv("VERCEL_ENV", "production")
	t.Setenv("VERCEL_REGION", "iad1")
	var gotBody map[string]interface{}
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answers": {}}`))
	}))
	defer srv.Close()
	p, err := New(Config{APIKey: "k", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	model, _ := p.DecisionModel("m")
	q := map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "i"}}
	for _, level := range []string{"provider-default", "none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		l := types.ReasoningLevel(level)
		if _, err := model.DoDecide(context.Background(), provider.DecisionCallOptions{State: "s", Questions: q, Reasoning: &l}); err != nil {
			t.Fatalf("%s: %v", level, err)
		}
		if gotBody["reasoning"] != level {
			t.Errorf("reasoning %s: body %v", level, gotBody)
		}
	}
	for header, want := range map[string]string{"ai-o11y-deployment-id": "deployment-1", "ai-o11y-environment": "production", "ai-o11y-region": "iad1"} {
		if got := gotHeaders.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}
