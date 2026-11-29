package bedrock

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Every non-2xx IMDS response is a *ProviderError carrying the status,
// headers and body (no TS twin: the default APICallError retry rule applies).
func TestR102errIMDSStatusFailuresAreProviderErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failAt string
		what   string
	}{
		{"token", "/latest/api/token", "token"},
		{"role", "/latest/meta-data/iam/security-credentials/", "role"},
		{"credential", "/latest/meta-data/iam/security-credentials/role-a", "credential"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.failAt {
					w.Header().Set("Retry-After", "3")
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte("imds down"))
					return
				}
				switch r.URL.Path {
				case "/latest/api/token":
					_, _ = w.Write([]byte("tok"))
				case "/latest/meta-data/iam/security-credentials/":
					_, _ = w.Write([]byte("role-a"))
				}
			}))
			defer srv.Close()
			old := imdsBaseURL
			imdsBaseURL = srv.URL
			defer func() { imdsBaseURL = old }()

			_, err := instanceRoleCredentials(context.Background())
			var pe *providererrors.ProviderError
			if !errors.As(err, &pe) {
				t.Fatalf("want *ProviderError, got %T: %v", err, err)
			}
			if pe.StatusCode != 503 || pe.ResponseHeader("retry-after") != "3" || pe.ResponseBody != "imds down" || !pe.IsRetryable() {
				t.Fatalf("status=%d retry-after=%q body=%q retryable=%v", pe.StatusCode, pe.ResponseHeader("retry-after"), pe.ResponseBody, pe.IsRetryable())
			}
			if !strings.Contains(err.Error(), "IMDS "+tc.what+" request failed with status 503") {
				t.Fatalf("message = %q", err.Error())
			}
		})
	}
}
