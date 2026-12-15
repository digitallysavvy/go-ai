package ai

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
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

// core20Generate runs GenerateText on a recording model and returns the
// options the model received.
func core20Generate(t *testing.T, opts GenerateTextOptions) (*provider.GenerateOptions, error) {
	t.Helper()
	var got *provider.GenerateOptions
	opts.Model = &testutil.MockLanguageModel{
		DoGenerateFunc: func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			got = o
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	opts.Prompt = "hi"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := GenerateText(ctx, opts)
	return got, err
}

func TestTSPortCore20PrepareLanguageModelCallOptions(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: prepareLanguageModelCallOptions > valid inputs > should not throw an error for valid settings
	t.Run("valid settings do not throw", func(t *testing.T) {
		got, err := core20Generate(t, GenerateTextOptions{MaxTokens: core20Int(100), Temperature: f(0.7), TopP: f(0.9), TopK: core20Int(50), PresencePenalty: f(0.5), FrequencyPenalty: f(0.3), Seed: core20Int(42)})
		if err != nil {
			t.Fatalf("error = %v, want none", err)
		}
		if got == nil || *got.MaxTokens != 100 || *got.Seed != 42 || *got.TopK != 50 {
			t.Fatalf("settings did not reach the model: %+v", got)
		}
	})
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: prepareLanguageModelCallOptions > valid inputs > should allow undefined values for optional settings
	t.Run("undefined values for optional settings do not throw", func(t *testing.T) {
		got, err := core20Generate(t, GenerateTextOptions{})
		if err != nil {
			t.Fatalf("error = %v, want none", err)
		}
		if got.MaxTokens != nil || got.Temperature != nil || got.TopP != nil || got.TopK != nil || got.PresencePenalty != nil || got.FrequencyPenalty != nil || got.Seed != nil {
			t.Fatalf("unset settings reached the model as set: %+v", got)
		}
	})
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: prepareLanguageModelCallOptions > invalid inputs > maxOutputTokens > should throw InvalidArgumentError if maxOutputTokens is less than 1
	t.Run("maxOutputTokens less than 1", func(t *testing.T) {
		_, err := core20Generate(t, GenerateTextOptions{MaxTokens: core20Int(0)})
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Field != "maxOutputTokens" || invalid.Value != 0 || invalid.Message != "maxOutputTokens must be >= 1" {
			t.Fatalf("error = %#v, want InvalidArgumentError maxOutputTokens value 0 'maxOutputTokens must be >= 1'", err)
		}
		if want := "Invalid argument for parameter maxOutputTokens: maxOutputTokens must be >= 1"; err.Error() != want {
			t.Fatalf("message = %q, want %q", err.Error(), want)
		}
	})
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: prepareLanguageModelCallOptions > reasoning > should pass through valid reasoning values
	t.Run("pass through valid reasoning values", func(t *testing.T) {
		for _, level := range []types.ReasoningLevel{types.ReasoningNone, types.ReasoningMinimal, types.ReasoningLow, types.ReasoningMedium, types.ReasoningHigh, types.ReasoningXHigh, types.ReasoningMax} {
			l := level
			got, err := core20Generate(t, GenerateTextOptions{Reasoning: &l})
			if err != nil {
				t.Fatal(err)
			}
			if got.Reasoning == nil || *got.Reasoning != level {
				t.Fatalf("reasoning %q reached the model as %v", level, got.Reasoning)
			}
		}
	})
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: prepareLanguageModelCallOptions > reasoning > should pass through provider-default
	t.Run("pass through provider-default", func(t *testing.T) {
		l := types.ReasoningDefault
		got, err := core20Generate(t, GenerateTextOptions{Reasoning: &l})
		if err != nil {
			t.Fatal(err)
		}
		if got.Reasoning == nil || *got.Reasoning != "provider-default" {
			t.Fatalf("reasoning reached the model as %v, want provider-default", got.Reasoning)
		}
	})
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: prepareLanguageModelCallOptions > reasoning > should pass through undefined
	t.Run("pass through undefined reasoning", func(t *testing.T) {
		got, err := core20Generate(t, GenerateTextOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got.Reasoning != nil {
			t.Fatalf("reasoning reached the model as %v, want unset", *got.Reasoning)
		}
	})
}

func TestTSPortCore20ToolTimeout(t *testing.T) {
	ms := func(n int) *time.Duration { d := time.Duration(n) * time.Millisecond; return &d }
	check := func(t *testing.T, cfg *TimeoutConfig, want *time.Duration) {
		t.Helper()
		got := cfg.GetToolTimeout("testTool")
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Fatalf("GetToolTimeout = %v, want %v", got, want)
		}
	}
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: timeout helpers (from request-options) > getToolTimeoutMs > should return undefined when timeout is undefined
	t.Run("undefined timeout", func(t *testing.T) { check(t, nil, nil) })
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: timeout helpers (from request-options) > getToolTimeoutMs > should return undefined when timeout is a number
	t.Run("number timeout", func(t *testing.T) {
		// TS `timeout: 5000` is the total timeout; Go has no number form, the
		// nearest input is a config with only Total set.
		check(t, &TimeoutConfig{Total: ms(5000)}, nil)
	})
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: timeout helpers (from request-options) > getToolTimeoutMs > should return undefined when toolMs is not set
	t.Run("toolMs not set", func(t *testing.T) { check(t, &TimeoutConfig{Total: ms(10000)}, nil) })
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: timeout helpers (from request-options) > getToolTimeoutMs > should return toolMs when set
	t.Run("toolMs set", func(t *testing.T) { check(t, &TimeoutConfig{ToolMs: ms(3000)}, ms(3000)) })
	// TS: packages/ai/src/prompt/prepare-language-model-call-options.test.ts :: timeout helpers (from request-options) > getToolTimeoutMs > should return toolMs alongside other timeout values
	t.Run("toolMs alongside other timeout values", func(t *testing.T) {
		check(t, &TimeoutConfig{Total: ms(30000), PerStep: ms(10000), ToolMs: ms(5000)}, ms(5000))
	})
}
