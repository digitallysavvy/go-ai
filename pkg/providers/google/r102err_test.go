package google

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// The auth token request failure is a *ProviderError (status, headers and
// body reachable with errors.As) with the TS message text; TS throws a plain
// Error there, so it is not retryable even at 429 / 5xx.
func TestR102errRealtimeAuthTokenFailureIsProviderError(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(status)
			_, _ = w.Write([]byte("nope"))
		}))
		_, err := NewRealtimeModel(New(Config{APIKey: "test-key", BaseURL: srv.URL + "/v1beta"}), "gemini-2.0-flash-live-001").
			DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{})
		srv.Close()
		var pe *providererrors.ProviderError
		if !errors.As(err, &pe) {
			t.Fatalf("status %d: want *ProviderError, got %T: %v", status, err, err)
		}
		if pe.StatusCode != status || pe.ResponseHeader("retry-after") != "5" || pe.ResponseBody != "nope" {
			t.Fatalf("status %d: got status=%d retry-after=%q body=%q", status, pe.StatusCode, pe.ResponseHeader("retry-after"), pe.ResponseBody)
		}
		if pe.IsRetryable() {
			t.Fatalf("status %d: TS plain Error is never retried", status)
		}
		if !strings.Contains(err.Error(), "Google realtime auth token request failed: ") || strings.Contains(err.Error(), "test-key") {
			t.Fatalf("message = %q", err.Error())
		}
	}
}
