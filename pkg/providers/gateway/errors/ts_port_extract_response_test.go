package errors

import (
	stderrors "errors"
	"reflect"
	"testing"
)

// Ported from packages/gateway/src/errors/extract-api-call-response.test.ts.
// TS calls extractApiCallResponse(APICallError); Go has no APICallError with a
// separate parsed `data` field: the same extraction is the response of the
// GatewayResponseError that CreateGatewayErrorFromResponse builds from a body
// that is not a valid gateway error (the "data undefined" branch of TS). A
// body that is a valid gateway error becomes a typed error, so inputs that TS
// passes through as parsed data are not observable in Go (see the N/A rows).
func tsExtractResponse(t *testing.T, body []byte) interface{} {
	t.Helper()
	err := CreateGatewayErrorFromResponse(body, 500, "Request failed", nil, "")
	var re *GatewayResponseError
	if !stderrors.As(err, &re) {
		t.Fatalf("error %T is not a GatewayResponseError", err)
	}
	return re.Response
}

func TestTSPortExtractAPICallResponse(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		want interface{}
	}{
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is undefined > should parse and return responseBody as JSON when valid
		{"valid JSON body", []byte(`{"ferror":{"message":"Malformed error","type":"model_not_found"}}`),
			map[string]interface{}{"ferror": map[string]interface{}{"message": "Malformed error", "type": "model_not_found"}}},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is undefined > should return raw responseBody when JSON parsing fails
		{"invalid JSON body", []byte("This is not valid JSON"), "This is not valid JSON"},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is undefined > should handle HTML error responses
		{"HTML body", []byte("<html><body><h1>500 Internal Server Error</h1></body></html>"), "<html><body><h1>500 Internal Server Error</h1></body></html>"},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is undefined > should handle empty string responseBody
		{"empty body", []byte(""), ""},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is undefined > should handle malformed JSON gracefully
		{"malformed JSON", []byte(`{"incomplete": json`), `{"incomplete": json`},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when error.data is undefined > should return raw responseBody when JSON contains forbidden prototype keys
		{"forbidden prototype keys", []byte(`{"__proto__": {"polluted": true}}`), `{"__proto__": {"polluted": true}}`},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when responseBody is not available > should return empty object when both data and responseBody are undefined
		{"no body", nil, map[string]interface{}{}},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > when responseBody is not available > should return empty object when responseBody is null
		{"null body", nil, map[string]interface{}{}},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > edge cases > should handle numeric responseBody
		{"numeric body", []byte("404"), float64(404)},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > edge cases > should handle boolean responseBody
		{"boolean body", []byte("true"), true},
		// TS: packages/gateway/src/errors/extract-api-call-response.test.ts :: extractResponseFromAPICallError > edge cases > should handle array responseBody
		{"array body", []byte(`["error1","error2","error3"]`), []interface{}{"error1", "error2", "error3"}},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			if got := tsExtractResponse(t, c.body); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("response = %#v, want %#v", got, c.want)
			}
		})
	}
}
