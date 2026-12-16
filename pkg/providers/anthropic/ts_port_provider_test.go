package anthropic

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/anthropic/src/anthropic-provider.test.ts, over the
// in-memory transport of ts_port_files_test.go. Go idiom: a TS constructor
// throw is an InvalidArgumentError returned by the first request (New never
// panics on user input); a token supplier is Config.AuthTokenFunc.

func tsProviderPrompt() *provider.GenerateOptions {
	return &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}}
}

func tsProviderModel(t *testing.T, f *tsFilesFake, cfg Config) provider.LanguageModel {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", "")
	cfg.HTTPClient = &http.Client{Transport: f}
	m, err := New(cfg).LanguageModel("claude-3-haiku-20240307")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TS: packages/anthropic/src/anthropic-provider.test.ts :: createAnthropic > baseURL configuration > rejects an empty baseURL option during provider creation
func TestTSPortProviderRejectsEmptyBaseURL(t *testing.T) {
	// Go: "" means unset, so the nearest input is a whitespace-only baseURL
	// (the same TS validateBaseURL branch). The TS throw at creation is the
	// first request's error here; the creation-time timing is not asserted.
	f := tsBatchNeverCalled(t)
	m := tsProviderModel(t, f, Config{APIKey: "test-api-key", BaseURL: "   "})
	_, err := m.DoGenerate(context.Background(), tsProviderPrompt())
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "baseURL" || ia.Message != "baseURL must be a non-empty string." {
		t.Fatalf("err = %v, want InvalidArgumentError on baseURL: baseURL must be a non-empty string.", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-provider.test.ts :: anthropic provider - authentication > apiKey and authToken conflict > throws error when both apiKey and authToken options are provided
func TestTSPortProviderApiKeyAndAuthTokenConflict(t *testing.T) {
	f := tsBatchNeverCalled(t)
	m := tsProviderModel(t, f, Config{APIKey: "test-api-key", AuthToken: "test-auth-token"})
	_, err := m.DoGenerate(context.Background(), tsProviderPrompt())
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Message != "Both apiKey and authToken were provided. Please use only one authentication method." {
		t.Fatalf("err = %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-provider.test.ts :: anthropic provider - authentication > authToken option > propagates token supplier errors without sending an API request
func TestTSPortProviderTokenSupplierErrorPropagates(t *testing.T) {
	f := tsBatchNeverCalled(t)
	tokenErr := errors.New("Token exchange failed")
	m := tsProviderModel(t, f, Config{AuthTokenFunc: func(context.Context) (string, error) { return "", tokenErr }})
	_, err := m.DoGenerate(context.Background(), tsProviderPrompt())
	if !errors.Is(err, tokenErr) {
		t.Fatalf("err = %v, want the supplier's own error", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-provider.test.ts :: anthropic provider - authentication > authToken option > gets a fresh token for each stream with the same model
func TestTSPortProviderFreshTokenPerStream(t *testing.T) {
	f := &tsFilesFake{respond: func(*http.Request) (int, http.Header, []byte) {
		return 200, http.Header{"Content-Type": {"text/event-stream"}}, nil
	}}
	tokens := []string{"first-token", "refreshed-token"}
	calls := 0
	m := tsProviderModel(t, f, Config{AuthTokenFunc: func(context.Context) (string, error) {
		calls++
		return tokens[calls-1], nil
	}})
	for i := 0; i < 2; i++ {
		s, err := m.DoStream(context.Background(), tsProviderPrompt())
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Close() // TS stream.cancel()
	}
	if calls != 2 || len(f.calls) != 2 {
		t.Fatalf("supplier calls = %d, requests = %d, want 2 and 2", calls, len(f.calls))
	}
	if a, b := f.calls[0].Header.Get("Authorization"), f.calls[1].Header.Get("Authorization"); a != "Bearer first-token" || b != "Bearer refreshed-token" {
		t.Errorf("authorization = %q, %q", a, b)
	}
	if v := f.calls[1].Header.Values("anthropic-beta"); len(v) != 0 {
		t.Errorf("second request anthropic-beta = %v, want none", v)
	}
}

// TS: packages/anthropic/src/anthropic-provider.test.ts :: anthropic provider - custom provider name > should use custom provider name when specified
func TestTSPortProviderCustomName(t *testing.T) {
	m, err := New(Config{Name: "my-claude-proxy", APIKey: "test-api-key"}).LanguageModel("claude-3-haiku-20240307")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "my-claude-proxy" {
		t.Errorf("Provider() = %q", m.Provider())
	}
}

// TS: packages/anthropic/src/anthropic-provider.test.ts :: anthropic provider - custom provider name > should default to anthropic.messages when name not specified
func TestTSPortProviderDefaultName(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).LanguageModel("claude-3-haiku-20240307")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "anthropic.messages" {
		t.Errorf("Provider() = %q", m.Provider())
	}
}

// TS: packages/anthropic/src/anthropic-provider.test.ts :: anthropic provider - supportedUrls > should support image/* URLs
func TestTSPortProviderSupportedURLsImage(t *testing.T) {
	m, _ := New(Config{APIKey: "test-api-key"}).LanguageModel("claude-3-haiku-20240307")
	patterns := m.(interface{ SupportedURLs() map[string][]string }).SupportedURLs()["image/*"]
	if len(patterns) == 0 || !regexp.MustCompile(patterns[0]).MatchString("https://example.com/image.png") {
		t.Fatalf("image/* patterns = %v", patterns)
	}
}

// TS: packages/anthropic/src/anthropic-provider.test.ts :: anthropic provider - supportedUrls > should support application/pdf URLs
func TestTSPortProviderSupportedURLsPDF(t *testing.T) {
	m, _ := New(Config{APIKey: "test-api-key"}).LanguageModel("claude-3-haiku-20240307")
	patterns := m.(interface{ SupportedURLs() map[string][]string }).SupportedURLs()["application/pdf"]
	if len(patterns) == 0 || !regexp.MustCompile(patterns[0]).MatchString("https://arxiv.org/pdf/2401.00001") {
		t.Fatalf("application/pdf patterns = %v", patterns)
	}
}
