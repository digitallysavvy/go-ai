//go:build tsportred

package gateway

import (
	"context"
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// RED (finding): Provider.handleErrorWithContext returns a *providererrors.ProviderError
// unchanged (IsProviderError branch); TS asGatewayError converts an APICallError into a
// GatewayResponseError that keeps the status (200), the retryability and the original error as cause.
func TestTSPortAsGatewayErrorAPICallErrorRetryable(t *testing.T) {
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > APICallError with timeout cause > should preserve retryability for transport errors after response headers
	t.Run("retryability after response headers", func(t *testing.T) {
		yes := true
		api := &providererrors.ProviderError{Provider: "gateway", StatusCode: 200, Message: "Failed to process successful response", Retryable: &yes}
		got := tsgwAsErr(t, context.Background(), api)
		var re *gatewayerrors.GatewayResponseError
		if !errors.As(got, &re) || !re.IsRetryable() || re.GetStatusCode() != 200 || errors.Unwrap(re) != error(api) {
			t.Fatalf("got %T %v (retryable/status/cause not as TS)", got, got)
		}
	})
}
