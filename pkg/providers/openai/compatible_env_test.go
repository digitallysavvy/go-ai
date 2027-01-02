package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Generated test fixture, not a credential. Built from parts so that no
// source literal matches a token pattern.
func compatEnvFakeKey(prefix, body string) string { return prefix + body }

// compatCapture records every request a provider sends, in memory.
type compatCapture struct {
	mu   sync.Mutex
	reqs []*http.Request
}

func (c *compatCapture) client() *http.Client {
	return &http.Client{Transport: uaRoundTripper(func(req *http.Request) (*http.Response, error) {
		c.mu.Lock()
		c.reqs = append(c.reqs, req.Clone(context.Background()))
		c.mu.Unlock()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`))}, nil
	})}
}

func (c *compatCapture) requests() []*http.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*http.Request(nil), c.reqs...)
}

func compatGenerate(t *testing.T, cfg Config) error {
	t.Helper()
	model, err := New(cfg).ChatModel("model-id")
	if err != nil {
		return err
	}
	_, err = model.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "test"}})
	return err
}

// TS createOpenAICompatible (openai-compatible-provider.ts getHeaders) reads
// no environment variable: the key is options.apiKey or nothing. An
// OpenAI key in the environment must never reach the compatible host.
func TestCompatibleModeIgnoresOpenAIEnvironmentKey(t *testing.T) {
	envKey := compatEnvFakeKey("sk-", "FAKEcompatEnvKeyEXAMPLE0123456789")
	t.Setenv("OPENAI_API_KEY", envKey)
	t.Setenv("OPENAI_BASE_URL", "http://openai-env.invalid/v1")
	capture := &compatCapture{}
	err := compatGenerate(t, Config{Name: "thirdparty", BaseURL: "https://llm.example.com/v1", OpenAICompatible: true, HTTPClient: capture.client()})
	if err != nil {
		t.Fatalf("DoGenerate: %v (TS createOpenAICompatible needs no key)", err)
	}
	reqs := capture.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	req := reqs[0]
	if got := req.URL.String(); got != "https://llm.example.com/v1/chat/completions" {
		t.Errorf("url = %q, want the configured base URL", got)
	}
	for name, values := range req.Header {
		for _, v := range values {
			if strings.Contains(v, envKey) {
				t.Errorf("header %s carries the OPENAI_API_KEY value", name)
			}
		}
	}
	if got, ok := req.Header["Authorization"]; ok {
		t.Errorf("Authorization = %q, want no header (no key configured)", got)
	}
}

// Compatible mode never uses OPENAI_BASE_URL or the OpenAI default host: TS
// createOpenAICompatible requires its own baseURL.
func TestCompatibleModeWithoutBaseURLFailsBeforeSending(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", compatEnvFakeKey("sk-", "FAKEcompatEnvKeyEXAMPLE0123456789"))
	t.Setenv("OPENAI_BASE_URL", "https://openai-env.example.com/v1")
	capture := &compatCapture{}
	err := compatGenerate(t, Config{Name: "thirdparty", OpenAICompatible: true, APIKey: "caller-key", HTTPClient: capture.client()})
	if !providererrors.IsInvalidArgumentError(err) {
		t.Fatalf("err = %v (%T), want InvalidArgumentError on baseURL", err, err)
	}
	if n := len(capture.requests()); n != 0 {
		t.Fatalf("requests = %d, want 0", n)
	}
}

// What stays: an explicit key, an APIKeyFunc, a caller Authorization header
// and a wrapper's own APIKeyEnvVar behave as before; NoAPIKey is accepted.
func TestCompatibleModeExplicitCredentialsUnchanged(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", compatEnvFakeKey("sk-", "FAKEcompatEnvKeyEXAMPLE0123456789"))
	wrapperKey := compatEnvFakeKey("wk-", "FAKEwrapperEXAMPLE")
	t.Setenv("COMPAT_TEST_WRAPPER_KEY", wrapperKey)
	base := "https://llm.example.com/v1"
	for _, tc := range []struct {
		name string
		cfg  Config
		want []string // Authorization values; nil means no header
	}{
		{"explicit key", Config{APIKey: "caller-key"}, []string{"Bearer caller-key"}},
		{"key func", Config{APIKeyFunc: func(context.Context) (string, error) { return "func-key", nil }}, []string{"Bearer func-key"}},
		{"caller header", Config{Headers: map[string]string{"Authorization": "Token mine"}}, []string{"Token mine"}},
		{"caller header over key", Config{APIKey: "caller-key", Headers: map[string]string{"authorization": "Token mine"}}, []string{"Token mine"}},
		{"wrapper env var", Config{APIKeyEnvVar: "COMPAT_TEST_WRAPPER_KEY", APIKeyDescription: "Wrapper"}, []string{"Bearer " + wrapperKey}},
		{"no api key", Config{NoAPIKey: true}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := &compatCapture{}
			cfg := tc.cfg
			cfg.Name, cfg.BaseURL, cfg.OpenAICompatible, cfg.HTTPClient = "thirdparty", base, true, capture.client()
			if err := compatGenerate(t, cfg); err != nil {
				t.Fatal(err)
			}
			reqs := capture.requests()
			if len(reqs) != 1 {
				t.Fatalf("requests = %d, want 1", len(reqs))
			}
			got := reqs[0].Header.Values("Authorization")
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") || (tc.want == nil) != (got == nil) {
				t.Errorf("Authorization = %q, want %q", got, tc.want)
			}
		})
	}
	// An APIKeyFunc with no key to give stays an error with no request (the
	// round 117 rule; TS would send no header): not loosened here.
	capture := &compatCapture{}
	err := compatGenerate(t, Config{Name: "thirdparty", BaseURL: base, OpenAICompatible: true, APIKeyFunc: func(context.Context) (string, error) { return "", nil }, HTTPClient: capture.client()})
	if !providererrors.IsLoadAPIKeyError(err) || err.Error() != "thirdparty API key must be a non-empty string." || len(capture.requests()) != 0 {
		t.Fatalf("empty key func: err = %v, requests = %d; want LoadAPIKeyError and no request", err, len(capture.requests()))
	}
	// A wrapper's own variable, unset, is still its LoadAPIKeyError.
	t.Setenv("COMPAT_TEST_WRAPPER_KEY", "")
	capture = &compatCapture{}
	err = compatGenerate(t, Config{Name: "thirdparty", BaseURL: base, OpenAICompatible: true, APIKeyEnvVar: "COMPAT_TEST_WRAPPER_KEY", APIKeyDescription: "Wrapper", HTTPClient: capture.client()})
	if !providererrors.IsLoadAPIKeyError(err) || len(capture.requests()) != 0 {
		t.Fatalf("err = %v, requests = %d; want LoadAPIKeyError and no request", err, len(capture.requests()))
	}
}

// The plain OpenAI provider keeps reading OPENAI_API_KEY.
func TestPlainOpenAIStillReadsEnvironmentKey(t *testing.T) {
	envKey := compatEnvFakeKey("sk-", "FAKEplainEnvKeyEXAMPLE0123456789")
	t.Setenv("OPENAI_API_KEY", envKey)
	capture := &compatCapture{}
	if err := compatGenerate(t, Config{BaseURL: "https://api.example.com/v1", HTTPClient: capture.client()}); err != nil {
		t.Fatal(err)
	}
	if got := capture.requests()[0].Header.Get("Authorization"); got != "Bearer "+envKey {
		t.Errorf("Authorization = %q, want the environment key", got)
	}
}
