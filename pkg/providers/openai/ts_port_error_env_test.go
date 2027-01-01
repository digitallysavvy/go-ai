package openai

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Go idiom for the schema output: the parsed error value is the ProviderError
// message (error.message) and Data (the whole parsed body, code kept).
// TS: packages/openai/src/openai-error.test.ts :: openaiErrorDataSchema > should parse OpenRouter resource exhausted error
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
	want := map[string]interface{}{"error": map[string]interface{}{"message": message, "code": float64(429)}}
	if perr.Message != message || !reflect.DeepEqual(perr.Data, want) {
		t.Fatalf("message = %q, data = %#v", perr.Message, perr.Data)
	}
}

type tsportRoundTripper func(*http.Request) (*http.Response, error)

func (f tsportRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Go: a set-but-empty OPENAI_BASE_URL is rejected (os.LookupEnv); the empty
// `baseURL` option of TS is the Go zero value, "unset", and cannot be expressed.
// TS: packages/openai/src/openai-provider.test.ts :: createOpenAI > baseURL configuration > rejects an empty OPENAI_BASE_URL during provider creation
func TestTSPortProviderRejectsEmptyOpenAIBaseURLEnv(t *testing.T) {
	var urls []string
	client := &http.Client{Transport: tsportRoundTripper(func(r *http.Request) (*http.Response, error) {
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
	if !errors.As(err, &ia) || ia.Field != "baseURL" || ia.Message != "baseURL must be a non-empty string." || len(urls) != 0 {
		t.Fatalf("err = %v (requests to %v), want InvalidArgumentError baseURL 'baseURL must be a non-empty string.' and no request", err, urls)
	}
}
