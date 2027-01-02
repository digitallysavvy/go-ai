package gateway

import (
	"encoding/json"
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// TS key be73b930879c
// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is available > should return error.data even when it is null
func TestTSPortCodexNaportGatewayPrefersExplicitNullErrorData(t *testing.T) {
	apiErr := &providererrors.ProviderError{
		Provider:        "gateway",
		StatusCode:      500,
		Message:         "Request failed",
		Data:            json.RawMessage("null"),
		ResponseHeaders: map[string]string{},
		ResponseBody:    `{"fallback": "data"}`,
	}
	got := tsgwAsErr(t, t.Context(), apiErr)
	var gatewayErr *gatewayerrors.GatewayResponseError
	if !errors.As(got, &gatewayErr) {
		t.Fatalf("got %T %v, want GatewayResponseError", got, got)
	}
	if gatewayErr.Response != nil {
		t.Fatalf("response = %#v, want explicit null instead of the fallback body", gatewayErr.Response)
	}
}
