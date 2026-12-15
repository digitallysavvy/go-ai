package ai

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core20StreamError streams one error chunk through StreamText and returns
// the error StreamText hands to OnError (Go's counterpart of the TS
// normalizeStreamProviderError result for an error part).
func core20StreamError(t *testing.T, chunk provider.StreamChunk) error {
	t.Helper()
	model := &testutil.MockLanguageModel{
		ProviderName: "p",
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{chunk}), nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var got error
	result, err := StreamText(ctx, StreamTextOptions{
		Model: model, Prompt: "test",
		OnError:  func(_ context.Context, err error) { got = err },
		OnFinish: func(*StreamTextResult) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := result.ensureConsumed(); err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("OnError was not called")
	}
	return got
}

func core20Int(v int) *int { return &v }

func core20ExpectStreamError(t *testing.T, got error, message, errType string, code interface{}, status *int, retryable bool, data interface{}) {
	t.Helper()
	var se *providererrors.StreamProviderError
	if !errors.As(got, &se) {
		t.Fatalf("error = %T %v, want *StreamProviderError", got, got)
	}
	if se.Message != message || se.Type != errType || !reflect.DeepEqual(se.Code, code) || !reflect.DeepEqual(se.StatusCode, status) || se.IsRetryable != retryable || !reflect.DeepEqual(se.Data, data) {
		t.Fatalf("got message=%q type=%q code=%v status=%v retryable=%v data=%v; want message=%q type=%q code=%v status=%v retryable=%v data=%v",
			se.Message, se.Type, se.Code, se.StatusCode, se.IsRetryable, se.Data, message, errType, code, status, retryable, data)
	}
}

func TestTSPortCore20NormalizeStreamProviderError(t *testing.T) {
	yes, no := true, false
	// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > normalizes a typed overloaded provider error
	t.Run("typed overloaded provider error", func(t *testing.T) {
		data := map[string]interface{}{"message": "Overloaded", "type": "overloaded_error", "code": "provider_overloaded"}
		typed := providererrors.NewStreamProviderError("Overloaded", "p", "overloaded_error", "provider_overloaded", core20Int(529), &yes, data)
		got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Err: typed})
		core20ExpectStreamError(t, got, "Overloaded", "overloaded_error", "provider_overloaded", core20Int(529), true, data)
	})
	// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > uses provider-owned metadata without exposing the metadata wrapper as data
	t.Run("provider-owned metadata, wrapper not exposed as data", func(t *testing.T) {
		data := map[string]interface{}{"error": map[string]interface{}{"message": "Request too large", "type": "request_too_large"}}
		typed := providererrors.NewStreamProviderError("Request too large", "p", "request_too_large", nil, core20Int(413), &no, data)
		got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Err: typed})
		core20ExpectStreamError(t, got, "Request too large", "request_too_large", nil, core20Int(413), false, data)
	})
	// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > normalizes nested response failure payloads
	t.Run("nested response failure payloads", func(t *testing.T) {
		// TS passes the payload as the error itself; Go carries it as the
		// error chunk's Raw payload (the chunk's own error text is empty).
		data := map[string]interface{}{
			"type": "response.failed",
			"response": map[string]interface{}{"error": map[string]interface{}{
				"code": "rate_limit_exceeded", "message": "Try again later",
			}},
		}
		got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Raw: data})
		core20ExpectStreamError(t, got, "Try again later", "response.failed", "rate_limit_exceeded", nil, false, data)
	})
	// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > preserves existing Error instances
	t.Run("preserves existing Error instances", func(t *testing.T) {
		existing := errors.New("existing error")
		got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Err: existing})
		if got != existing {
			t.Fatalf("error = %#v, want the same error value %#v", got, existing)
		}
	})
	// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > preserves non-normalizable values
	t.Run("preserves non-normalizable values", func(t *testing.T) {
		// Records without a string message come back unchanged (TS toBe on
		// the same object; Go: the error value is not turned into a
		// StreamProviderError and keeps its text). A TS string or null error
		// has no Go form (an error part carries an error): the nearest input
		// is the chunk text, which Go wraps in a StreamProviderError with no
		// type, code, status or payload; the TS identity (toBe) assertion is
		// not made for those two.
		for _, row := range []struct {
			name string
			in   provider.StreamChunk
		}{
			{"type only", provider.StreamChunk{Type: provider.ChunkTypeError, Text: "", Raw: map[string]interface{}{"type": "overloaded_error"}}},
			{"numeric message", provider.StreamChunk{Type: provider.ChunkTypeError, Text: "", Raw: map[string]interface{}{"message": float64(123)}}},
		} {
			t.Run(row.name, func(t *testing.T) {
				got := core20StreamError(t, row.in)
				if providererrors.IsStreamProviderError(got) {
					t.Fatalf("error = %#v, want it left as the plain error", got)
				}
			})
		}
		for _, row := range []struct{ name, text string }{{"plain string", "plain string"}, {"null", ""}} {
			t.Run(row.name, func(t *testing.T) {
				got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Text: row.text})
				var se *providererrors.StreamProviderError
				if errors.As(got, &se) && (se.Type != "" || se.Code != nil || se.StatusCode != nil || se.IsRetryable || se.Data != nil || se.Message != row.text) {
					t.Fatalf("normalized %+v, want no inferred metadata and message %q", se, row.text)
				}
				if got.Error() != row.text && !(row.text == "" && got.Error() == "stream provider error") {
					t.Fatalf("error text = %q, want %q", got.Error(), row.text)
				}
			})
		}
	})
}
