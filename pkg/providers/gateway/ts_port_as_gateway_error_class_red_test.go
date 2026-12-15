//go:build tsportred

package gateway

import (
	"context"
	"errors"
	"net/http"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// RED: every APICallError (providererrors.ProviderError) must become a gateway
// error through TS asGatewayError -> createGatewayErrorFromResponse, with the
// APICallError as cause and isRetryable = (error.isRetryable && status < 400) ? true : default.
func TestTSPortAsGatewayErrorAPICallErrorClass(t *testing.T) {
	yes, no := true, false
	validBody := `{"error":{"message":"Upstream failed","type":"internal_server_error"}}`
	cases := []struct {
		name          string
		api           *providererrors.ProviderError
		wantType      string
		wantStatus    int
		wantRetryable bool
		wantMessage   string
	}{
		{"status 200 retryable no body", &providererrors.ProviderError{Provider: "gateway", StatusCode: 200, Message: "Failed to process successful response", Retryable: &yes},
			"response_error", 200, true, "Invalid error response format: Gateway request failed"},
		{"status 200 not retryable", &providererrors.ProviderError{Provider: "gateway", StatusCode: 200, Message: "Invalid JSON response", Retryable: &no},
			"response_error", 200, false, "Invalid error response format: Gateway request failed"},
		{"no status retryable", &providererrors.ProviderError{Provider: "gateway", Message: "Cannot connect to API", Retryable: &yes},
			"response_error", 500, true, "Invalid error response format: Gateway request failed"},
		{"no status not retryable falls to 500 default", &providererrors.ProviderError{Provider: "gateway", Message: "boom", Retryable: &no},
			"response_error", 500, true, "Invalid error response format: Gateway request failed"},
		{"status 400 retryable flag ignored", &providererrors.ProviderError{Provider: "gateway", StatusCode: 400, Message: "bad", Retryable: &yes},
			"response_error", 400, false, "Invalid error response format: Gateway request failed"},
		{"status 503 valid gateway body", &providererrors.ProviderError{Provider: "gateway", StatusCode: 503, Message: "x", ResponseBody: validBody},
			"internal_server_error", 503, true, "Upstream failed"},
		{"status 401 valid auth body", &providererrors.ProviderError{Provider: "gateway", StatusCode: 401, Message: "x", ResponseBody: `{"error":{"message":"no","type":"authentication_error"}}`},
			"authentication_error", 401, false, ""},
		{"data wins over body", &providererrors.ProviderError{Provider: "gateway", StatusCode: 429, Message: "x", ResponseBody: "not json",
			Data: map[string]interface{}{"error": map[string]interface{}{"message": "slow down", "type": "rate_limit_exceeded"}}},
			"rate_limit_exceeded", 429, true, "slow down"},
		{"non-JSON body kept raw", &providererrors.ProviderError{Provider: "gateway", StatusCode: 502, Message: "x", ResponseBody: "<html>bad gateway</html>"},
			"response_error", 502, true, "Invalid error response format: Gateway request failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := tsgwAsErr(t, context.Background(), c.api)
			var ge gatewayerrors.GatewayError
			if !errors.As(got, &ge) {
				t.Fatalf("got %T %v, want a gateway error", got, got)
			}
			if ge.GetType() != c.wantType || ge.GetStatusCode() != c.wantStatus || ge.IsRetryable() != c.wantRetryable {
				t.Fatalf("type/status/retryable = %s/%d/%v, want %s/%d/%v", ge.GetType(), ge.GetStatusCode(), ge.IsRetryable(), c.wantType, c.wantStatus, c.wantRetryable)
			}
			if c.wantMessage != "" && ge.Error() != c.wantMessage {
				t.Fatalf("message = %q, want %q", ge.Error(), c.wantMessage)
			}
			if errors.Unwrap(got) != error(c.api) {
				t.Fatalf("cause = %v, want the ProviderError", errors.Unwrap(got))
			}
		})
	}
	_ = http.StatusOK
}
