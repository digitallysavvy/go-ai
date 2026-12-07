package xai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestProviderHeadersTransportDoesNotReinjectCredentialsCrossOrigin(t *testing.T) {
	var mu sync.Mutex
	var gotAuth, gotProxyAuth, gotCookie, gotCustom string
	var hit bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotProxyAuth = r.Header.Get("Proxy-Authorization")
		gotCookie = r.Header.Get("Cookie")
		gotCustom = r.Header.Get("X-Custom")
		hit = true
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"grok","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer other.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/chat/completions", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	p, err := New(Config{
		Project: "test-proj",
		BaseURL: origin.URL,
		AuthToken: func(context.Context) (string, error) {
			return "vertex-token", nil
		},
		Headers: map[string]string{
			"Authorization":       "Bearer header-secret",
			"Proxy-Authorization": "Basic cHJveHk=",
			"Cookie":              "sid=secret",
			"X-Custom":            "kept",
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	m, err := p.LanguageModel("grok-3")
	if err != nil {
		t.Fatalf("LanguageModel: %v", err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Text: "hi"},
	}); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !hit {
		t.Fatal("redirect target was not reached")
	}
	if gotAuth != "" {
		t.Fatalf("cross-origin redirect received Authorization %q", gotAuth)
	}
	if gotProxyAuth != "" {
		t.Fatalf("cross-origin redirect received Proxy-Authorization %q", gotProxyAuth)
	}
	if gotCookie != "" {
		t.Fatalf("cross-origin redirect received Cookie %q", gotCookie)
	}
	if gotCustom != "kept" {
		t.Fatalf("non-credential header X-Custom = %q, want kept", gotCustom)
	}
}
