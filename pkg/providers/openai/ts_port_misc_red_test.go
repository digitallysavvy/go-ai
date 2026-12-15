//go:build tsportred

package openai

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Finding, not credited (run with -tags tsportred): openai-error.test.ts :: openaiErrorDataSchema > should parse OpenRouter resource exhausted error.
// TS keeps error.code 429 in the parsed value; Go keeps the message but ProviderError.ErrorCode is "" for a numeric code.
func TestTSPortOpenAIErrorParsesOpenRouterResourceExhausted(t *testing.T) {
	const message = "{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n"
	body := `{"error":{"message":"{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n","code":429}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "test-api-key", BaseURL: srv.URL}).ChatModel("gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) {
		t.Fatalf("err = %v", err)
	}
	// Go idiom: the schema's parsed value is observable as the error message
	// and code of the API error (a numeric code is kept as its text).
	if perr.Message != message || perr.ErrorCode != "429" {
		t.Fatalf("message = %q, code = %q", perr.Message, perr.ErrorCode)
	}
}

// Finding, not credited (run with -tags tsportred): openai-provider.test.ts
// :: createOpenAI > baseURL configuration > rejects an empty OPENAI_BASE_URL
// during provider creation. TS treats a present but empty OPENAI_BASE_URL as an
// invalid base URL; Go reads it with os.Getenv, so empty means unset and the
// default endpoint is used. (The empty `baseURL` option case cannot be
// expressed in Go: Config.BaseURL "" is the zero value, "unset".)
type tsportRedRoundTripper func(*http.Request) (*http.Response, error)

func (f tsportRedRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTSPortRedProviderRejectsEmptyOpenAIBaseURLEnv(t *testing.T) {
	// No network: every request is answered by a fake transport that records it.
	var urls []string
	client := &http.Client{Transport: tsportRedRoundTripper(func(r *http.Request) (*http.Response, error) {
		urls = append(urls, r.URL.String())
		return nil, errors.New("fake transport: no network")
	})}
	t.Setenv("OPENAI_BASE_URL", "")
	m, err := New(Config{APIKey: "test-api-key", HTTPClient: client}).ChatModel("gpt-4o")
	if err != nil {
		return // rejected at creation
	}
	_, err = m.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "baseURL" || ia.Message != "baseURL must be a non-empty string." {
		t.Fatalf("err = %v (requests to %v), want InvalidArgumentError baseURL 'baseURL must be a non-empty string.'", err, urls)
	}
}
