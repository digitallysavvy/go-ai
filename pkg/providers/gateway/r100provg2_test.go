package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
