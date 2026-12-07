package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// A failed models request is a typed API error with status, headers and body.
func TestR102integModelCatalogFailureIsProviderError(t *testing.T) {
	r := ModelCatalogRefresher{APIKey: "k", Endpoint: "https://api.openai.test/v1/models", HTTPClient: &http.Client{Transport: r101integRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Status: "503 Service Unavailable", Request: r,
			Header: http.Header{"Retry-After": {"7"}},
			Body:   io.NopCloser(strings.NewReader(`{"error":"down"}`))}, nil
	})}}
	_, err := r.Fetch(context.Background())
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T %v, want *ProviderError", err, err)
	}
	if pe.StatusCode != 503 || pe.ResponseHeader("retry-after") != "7" || !strings.Contains(pe.ResponseBody, "down") || !pe.IsRetryable() {
		t.Fatalf("status=%d retry-after=%q body=%q retryable=%v", pe.StatusCode, pe.ResponseHeader("retry-after"), pe.ResponseBody, pe.IsRetryable())
	}
	if !strings.Contains(err.Error(), "openai models request failed: 503 Service Unavailable") {
		t.Fatalf("err text = %q", err.Error())
	}
}
