package errors_test

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/groq"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
)

const r102errBody = `{"error":{"message":"slow down","type":"rate_limit"}}`

func r102errRateLimitServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(r102errBody))
	}))
}

// TS has no RateLimitError: a 429 is an APICallError. IsRateLimitError
// reports it for a *ProviderError with status 429 (wrapped or not).
func TestR102errIsRateLimitErrorReportsStatus429(t *testing.T) {
	t.Parallel()
	p429 := errors.NewProviderError("openai", 429, "", "slow down", nil)
	if !errors.IsRateLimitError(p429) {
		t.Fatal("429 ProviderError must be a rate limit error")
	}
	if !errors.IsRateLimitError(fmt.Errorf("wrapped: %w", p429)) {
		t.Fatal("wrapped 429 ProviderError must be a rate limit error")
	}
	cause := &internalhttp.HTTPStatusError{StatusCode: 429, Body: []byte("x")}
	if !errors.IsRateLimitError(errors.NewProviderError("p", 0, "", "m", cause)) {
		t.Fatal("ProviderError derived from a 429 HTTP cause must be a rate limit error")
	}
	if !errors.IsRateLimitError(cause) {
		t.Fatal("a bare 429 HTTPStatusError must be a rate limit error")
	}
	for _, code := range []int{0, 400, 401, 500, 503} {
		if errors.IsRateLimitError(errors.NewProviderError("openai", code, "", "m", nil)) {
			t.Fatalf("status %d must not be a rate limit error", code)
		}
	}
	if errors.IsRateLimitError(nil) || errors.IsRateLimitError(stderrors.New("429")) {
		t.Fatal("nil and plain errors are not rate limit errors")
	}
	if !errors.IsRateLimitError(&errors.RateLimitError{Provider: "x"}) { //nolint:staticcheck // deprecated type still recognised
		t.Fatal("RateLimitError must still be recognised")
	}
}

// A failure before the first stream chunk is a *ProviderError (TS APICallError
// thrown from doStream), reachable with errors.As with status, headers, body
// and the 429 retry rule.
func TestR102errStreamStartFailureIsProviderError(t *testing.T) {
	srv := r102errRateLimitServer()
	defer srv.Close()

	build := map[string]func() (provider.LanguageModel, error){
		"openai": func() (provider.LanguageModel, error) {
			return openai.New(openai.Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("gpt-4o")
		},
		"anthropic": func() (provider.LanguageModel, error) {
			return anthropic.New(anthropic.Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("claude-sonnet-4-5")
		},
		"google": func() (provider.LanguageModel, error) {
			return google.New(google.Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("gemini-2.5-flash")
		},
		"groq": func() (provider.LanguageModel, error) {
			return groq.New(groq.Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("llama-3.3-70b-versatile")
		},
	}
	for name, mk := range build {
		t.Run(name, func(t *testing.T) {
			model, err := mk()
			if err != nil {
				t.Fatal(err)
			}
			opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}
			for mode, call := range map[string]func() error{
				"stream": func() error {
					s, err := model.DoStream(context.Background(), opts)
					if s != nil {
						_ = s.Close()
					}
					return err
				},
				"generate": func() error {
					_, err := model.DoGenerate(context.Background(), opts)
					return err
				},
			} {
				err := call()
				var pe *errors.ProviderError
				if !stderrors.As(err, &pe) {
					t.Fatalf("%s %s: want *ProviderError, got %T: %v", name, mode, err, err)
				}
				if pe.StatusCode != 429 || pe.ResponseHeader("retry-after") != "7" || pe.ResponseBody != r102errBody {
					t.Fatalf("%s %s: status=%d retry-after=%q body=%q", name, mode, pe.StatusCode, pe.ResponseHeader("retry-after"), pe.ResponseBody)
				}
				if !pe.IsRetryable() || !errors.IsRateLimitError(err) {
					t.Fatalf("%s %s: 429 must be retryable and a rate limit error", name, mode)
				}
			}
		})
	}
}
