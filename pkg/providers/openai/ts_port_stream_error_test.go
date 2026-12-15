package openai

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of the createOpenAIProviderStreamError describe of
// openai-stream-error.test.ts. TS returns an object {message, type, code,
// statusCode, isRetryable, data}; Go splits it between the parsed frame
// (message, type) and the *ProviderError built from it (code as a string,
// status code, retryability, data), so both are checked.
func TestTSPortCreateOpenAIProviderStreamError(t *testing.T) {
	check := func(t *testing.T, data string, wantMessage, wantType, wantCode string, wantStatus int, wantRetryable bool) {
		t.Helper()
		raw := json.RawMessage(data)
		frame := parseOpenAIStreamError(raw)
		if frame == nil || frame.Message != wantMessage || frame.Type != wantType {
			t.Fatalf("frame = %#v, want message %q type %q", frame, wantMessage, wantType)
		}
		var pe *providererrors.ProviderError
		if !errors.As(newOpenAIStreamProviderError("openai", raw, http.Header{}), &pe) {
			t.Fatal("not a ProviderError")
		}
		if pe.Message != wantMessage || pe.ErrorCode != wantCode || pe.StatusCode != wantStatus {
			t.Fatalf("error = %+v, want message %q code %q status %d", pe, wantMessage, wantCode, wantStatus)
		}
		if pe.Retryable == nil || *pe.Retryable != wantRetryable {
			t.Fatalf("retryable = %v, want %v", pe.Retryable, wantRetryable)
		}
		var want interface{}
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(pe.Data, want) {
			t.Fatalf("data = %#v, want %#v", pe.Data, want)
		}
	}

	// TS: packages/openai/src/openai-stream-error.test.ts :: createOpenAIProviderStreamError > classifies a documented top-level rate-limit event
	t.Run("classifies a documented top-level rate-limit event", func(t *testing.T) {
		check(t, `{"type":"error","code":"rate_limit_exceeded","message":"Rate limit reached","param":null}`,
			"Rate limit reached", "error", "rate_limit_exceeded", 429, true)
	})
	// TS: packages/openai/src/openai-stream-error.test.ts :: createOpenAIProviderStreamError > classifies insufficient quota as non-retryable
	t.Run("classifies insufficient quota as non-retryable", func(t *testing.T) {
		check(t, `{"type":"error","code":"insufficient_quota","message":"You exceeded your current quota.","param":null}`,
			"You exceeded your current quota.", "error", "insufficient_quota", 429, false)
	})
	// TS: packages/openai/src/openai-stream-error.test.ts :: createOpenAIProviderStreamError > preserves the provider type when code is an HTTP status
	t.Run("preserves the provider type when code is an HTTP status", func(t *testing.T) {
		check(t, `{"type":"rate_limit_error","code":"429","message":"Rate limit reached"}`,
			"Rate limit reached", "rate_limit_error", "429", 429, true)
	})
	// TS: packages/openai/src/openai-stream-error.test.ts :: createOpenAIProviderStreamError > classifies a response.failed server error by its provider code
	t.Run("classifies a response.failed server error by its provider code", func(t *testing.T) {
		check(t, `{"type":"response.failed","response":{"error":{"code":"server_error","message":"Response failed"}}}`,
			"Response failed", "response.failed", "server_error", 500, true)
	})
}
