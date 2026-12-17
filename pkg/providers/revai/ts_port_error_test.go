package revai

import (
	"errors"
	"reflect"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/revai/src/revai-error.test.ts :: revaiErrorDataSchema > should parse Rev.ai resource exhausted error
func TestTSPortErrorParsesResourceExhausted(t *testing.T) {
	const message = "{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n"
	body := `{"error":{"message":"{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n","code":429}}`
	err := handleError(&internalhttp.HTTPStatusError{StatusCode: 429, Body: []byte(body)})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) {
		t.Fatalf("%T", err)
	}
	want := map[string]interface{}{"error": map[string]interface{}{"message": message, "code": float64(429)}}
	if perr.Message != message || !reflect.DeepEqual(perr.Data, want) {
		t.Fatalf("message = %q data = %#v", perr.Message, perr.Data)
	}
}
