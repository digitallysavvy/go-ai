package errors

import (
	"reflect"
	"testing"
)

// TS extractApiCallResponse returns {} when the error has no data and a null
// responseBody; createGatewayErrorFromResponse keeps it as response.
func TestR100provg2NilBodyResponseIsEmptyObject(t *testing.T) {
	err := CreateGatewayErrorFromResponse(nil, 500, "Gateway request failed", nil, "")
	re, ok := err.(*GatewayResponseError)
	if !ok {
		t.Fatalf("got %T", err)
	}
	if !reflect.DeepEqual(re.Response, map[string]interface{}{}) {
		t.Fatalf("Response = %#v, want empty object", re.Response)
	}
}
