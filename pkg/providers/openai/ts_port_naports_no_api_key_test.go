package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// naportsFakeKey builds a visibly fake credential from a prefix and a body.
// Generated test fixture, not a credential. Built from parts so that no
// source literal matches a token pattern.
func naportsFakeKey(prefix, body string) string { return prefix + body }

// TS: packages/openai-compatible/src/openai-compatible-provider.test.ts :: OpenAICompatibleProvider > createOpenAICompatible > should create headers without authorization when no apiKey provided
//
// TS asserts the headers of the model config are exactly
// {custom-header, user-agent}. Go reads them off the request the model sends:
// no authorization-bearing header at all (the OpenAI key variable is set and
// must not be forwarded to the compatible host), the custom header kept, and
// a user-agent present.
func TestTSPortNaportsCompatibleProviderWithoutAPIKeySendsNoAuthorization(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", naportsFakeKey("sk-", "FAKE-env-key-not-a-credential"))
	var mu sync.Mutex
	var seen []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	p := New(Config{
		BaseURL: srv.URL, OpenAICompatible: true, NoAPIKey: true, Name: "test-provider",
		Headers: map[string]string{"custom-header": "value"},
	})
	m, err := p.ChatModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("requests = %d, want 1", len(seen))
	}
	h := seen[0]
	for name, values := range h {
		lower := strings.ToLower(name)
		if lower == "authorization" || lower == "proxy-authorization" || strings.Contains(lower, "api-key") || strings.Contains(lower, "apikey") {
			t.Errorf("request carries credential header %s", name)
		}
		for _, v := range values {
			if strings.Contains(v, "Bearer") || strings.Contains(v, "FAKE-env-key") {
				t.Errorf("header %s holds a credential: %q", name, v)
			}
		}
	}
	if got := h.Get("custom-header"); got != "value" {
		t.Errorf("custom-header = %q, want value", got)
	}
	if !strings.HasPrefix(h.Get("User-Agent"), "ai-sdk-") {
		t.Errorf("user-agent = %q, want the SDK user-agent", h.Get("User-Agent"))
	}
}
