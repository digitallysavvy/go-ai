package gateway

import (
	"context"
	"errors"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ports of the extract-api-call-response.test.ts cases that need an
// APICallError with parsed data. Go has no standalone extractApiCallResponse:
// the response it extracts is observed through the gateway error that
// asGatewayError builds from it (Provider.handleErrorWithContext).

// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is available > should return error.data when successfully parsed by AI SDK
func TestTSPortExtractAPICallResponseReturnsParsedData(t *testing.T) {
	api := &providererrors.ProviderError{
		Provider: "gateway", StatusCode: 401, Message: "Request failed",
		Data: map[string]interface{}{"error": map[string]interface{}{"message": "Parsed error", "type": "authentication_error"}},
		// The body is a different, non-gateway payload: using it would give a
		// GatewayResponseError, using the parsed data gives the typed error.
		ResponseBody: `{"different":"data"}`,
	}
	got := tsgwAsErr(t, context.Background(), api)
	var auth *gatewayerrors.GatewayAuthenticationError
	if !errors.As(got, &auth) {
		t.Fatalf("got %T %v, want the authentication error built from Data", got, got)
	}
	if auth.GetRawType() != "authentication_error" || auth.GetStatusCode() != 401 {
		t.Fatalf("rawType = %q, status = %d", auth.GetRawType(), auth.GetStatusCode())
	}
}

// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is available > should return error.data even when it is an empty object
func TestTSPortExtractAPICallResponseReturnsEmptyObjectData(t *testing.T) {
	api := &providererrors.ProviderError{
		Provider: "gateway", StatusCode: 400, Message: "Request failed",
		Data: map[string]interface{}{}, ResponseBody: `{"fallback":"data"}`,
	}
	got := tsgwAsErr(t, context.Background(), api)
	var re *gatewayerrors.GatewayResponseError
	if !errors.As(got, &re) {
		t.Fatalf("got %T %v, want a GatewayResponseError", got, got)
	}
	if want := map[string]interface{}{}; !reflect.DeepEqual(re.Response, want) {
		t.Fatalf("Response = %#v, want %#v (not the body)", re.Response, want)
	}
}

// The complex body is itself a valid gateway error payload, so the typed
// error is the observable result of extracting it: message, raw type and
// status come from the parsed body.
// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is undefined > should parse complex nested JSON structures
func TestTSPortExtractAPICallResponseParsesComplexNestedJSON(t *testing.T) {
	body := `{"error":{"message":"Complex error","type":"validation_error","details":{"field":"prompt","issues":[{"code":"too_long","message":"Prompt exceeds maximum length"},{"code":"invalid_format","message":"Contains invalid characters"}]}},"metadata":{"requestId":"12345","timestamp":"2024-01-01T00:00:00Z"}}`
	api := &providererrors.ProviderError{Provider: "gateway", StatusCode: 400, Message: "Request failed", ResponseBody: body}
	got := tsgwAsErr(t, context.Background(), api)
	var ise *gatewayerrors.GatewayInternalServerError
	if !errors.As(got, &ise) {
		t.Fatalf("got %T %v, want the error built from the parsed body", got, got)
	}
	if ise.GetRawType() != "validation_error" || ise.GetStatusCode() != 400 || ise.Error() != "Complex error" {
		t.Fatalf("rawType = %q, status = %d, message = %q", ise.GetRawType(), ise.GetStatusCode(), ise.Error())
	}
}
