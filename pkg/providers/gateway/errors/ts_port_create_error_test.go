package errors

import (
	stderrors "errors"
	"testing"
)

func TestTSPortCreateGatewayErrorTypeNull(t *testing.T) {
	// TS: packages/gateway/src/errors/create-gateway-error.test.ts :: Error response edge cases > should handle error type as null
	err := CreateGatewayErrorFromResponse([]byte(`{"error":{"message":"Some error","type":null}}`), 500, "default", nil, "")
	var target *GatewayInternalServerError
	if !stderrors.As(err, &target) {
		t.Fatalf("error %T is not a GatewayInternalServerError", err)
	}
}
