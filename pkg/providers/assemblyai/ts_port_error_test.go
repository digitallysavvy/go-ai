package assemblyai

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func tsPortAssemblyAIError(t *testing.T, status int, statusText, body string) *providererrors.ProviderError {
	t.Helper()
	m := &TranscriptionModel{}
	var perr *providererrors.ProviderError
	if !errors.As(m.handleError(&internalhttp.HTTPStatusError{StatusCode: status, StatusText: statusText, Body: []byte(body)}), &perr) {
		t.Fatalf("not a ProviderError for %s", body)
	}
	return perr
}

func tsPortNestedBody(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(map[string]interface{}{"error": map[string]interface{}{"message": tsPortNestedMessage, "code": 429}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const tsPortNestedMessage = "{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n"

func TestTSPortAssemblyAIErrorSchemaAndHandler(t *testing.T) {
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiErrorDataSchema > should parse AssemblyAI resource exhausted error
	t.Run("resource exhausted", func(t *testing.T) {
		body := tsPortNestedBody(t)
		e := tsPortAssemblyAIError(t, 429, "", body)
		want := map[string]interface{}{"error": map[string]interface{}{"message": "{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n", "code": float64(429)}}
		if !reflect.DeepEqual(e.Data, want) {
			t.Fatalf("data = %#v", e.Data)
		}
	})
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiErrorDataSchema > should parse the documented flat error shape
	t.Run("flat shape", func(t *testing.T) {
		e := tsPortAssemblyAIError(t, 401, "", `{"error":"Invalid API key"}`)
		if !reflect.DeepEqual(e.Data, map[string]interface{}{"error": "Invalid API key"}) {
			t.Fatalf("data = %#v", e.Data)
		}
	})
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiErrorDataSchema > should parse the documented flat error shape with a status
	t.Run("flat shape with a status", func(t *testing.T) {
		e := tsPortAssemblyAIError(t, 400, "", `{"error":"format_text must be a Boolean","status":"error"}`)
		if !reflect.DeepEqual(e.Data, map[string]interface{}{"error": "format_text must be a Boolean"}) {
			t.Fatalf("data = %#v", e.Data)
		}
	})
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiErrorDataSchema > should parse the flat error shape with an unexpected status value
	t.Run("flat shape with an unexpected status", func(t *testing.T) {
		e := tsPortAssemblyAIError(t, 401, "", `{"error":"Invalid API key","status":"unexpected"}`)
		if !reflect.DeepEqual(e.Data, map[string]interface{}{"error": "Invalid API key"}) {
			t.Fatalf("data = %#v", e.Data)
		}
	})
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiFailedResponseHandler > should use the flat error message
	t.Run("flat message", func(t *testing.T) {
		e := tsPortAssemblyAIError(t, 401, "", `{"error":"Invalid API key"}`)
		if e.Message != "Invalid API key" || e.StatusCode != 401 || !reflect.DeepEqual(e.Data, map[string]interface{}{"error": "Invalid API key"}) {
			t.Fatalf("error = %+v", e)
		}
	})
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiFailedResponseHandler > should use the flat error message with a status
	t.Run("flat message with a status", func(t *testing.T) {
		e := tsPortAssemblyAIError(t, 400, "", `{"error":"format_text must be a Boolean","status":"error"}`)
		if e.Message != "format_text must be a Boolean" || e.StatusCode != 400 || !reflect.DeepEqual(e.Data, map[string]interface{}{"error": "format_text must be a Boolean"}) {
			t.Fatalf("error = %+v", e)
		}
	})
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiFailedResponseHandler > should keep using the nested error message
	t.Run("nested message", func(t *testing.T) {
		e := tsPortAssemblyAIError(t, 429, "", tsPortNestedBody(t))
		want := map[string]interface{}{"error": map[string]interface{}{"message": "{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n", "code": float64(429)}}
		if e.Message != "{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n" || e.StatusCode != 429 || !reflect.DeepEqual(e.Data, want) {
			t.Fatalf("error = %+v", e)
		}
	})
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiFailedResponseHandler > should fall back to the status text for an unrecognized error body
	t.Run("unrecognized body", func(t *testing.T) {
		e := tsPortAssemblyAIError(t, 500, "Internal Server Error", `{"foo":"bar"}`)
		if e.Message != "Internal Server Error" || e.StatusCode != 500 || e.ResponseBody != `{"foo":"bar"}` {
			t.Fatalf("error = %+v", e)
		}
	})
	// TS: packages/assemblyai/src/assemblyai-error.test.ts :: assemblyaiFailedResponseHandler > should fall back to the status text for a non-JSON error body
	t.Run("non-JSON body", func(t *testing.T) {
		e := tsPortAssemblyAIError(t, 502, "Bad Gateway", "not json")
		if e.Message != "Bad Gateway" || e.StatusCode != 502 || e.ResponseBody != "not json" {
			t.Fatalf("error = %+v", e)
		}
	})
}
