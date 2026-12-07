package google

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestRealtimeClientSecretCrossOriginRedirectDropsAuthHeaders(t *testing.T) {
	var mu sync.Mutex
	var gotAuth string
	var hit bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth, hit = r.Header.Get("Authorization"), true
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"auth_tokens/tok-1","expireTime":"2099-01-01T00:00:00Z"}`))
	}))
	defer other.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1alpha/auth_tokens", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	baseClient := &http.Client{
		Transport: googleRedirectInjectRT{base: http.DefaultTransport},
	}
	p := New(Config{
		APIKey:     "goog-test-key",
		BaseURL:    origin.URL,
		HTTPClient: baseClient,
	})
	m, err := p.RealtimeModel("gemini-2.0-flash-exp")
	if err != nil {
		t.Fatalf("RealtimeModel: %v", err)
	}
	creator, ok := m.(provider.RealtimeClientSecretCreator)
	if !ok {
		t.Fatal("RealtimeModel does not implement RealtimeClientSecretCreator")
	}
	res, err := creator.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{})
	if err != nil {
		t.Fatalf("CreateClientSecret: %v", err)
	}
	if res.Token != "auth_tokens/tok-1" {
		t.Fatalf("Token = %q", res.Token)
	}
	mu.Lock()
	defer mu.Unlock()
	if !hit {
		t.Fatal("redirect target was not reached")
	}
	if gotAuth != "" {
		t.Fatalf("cross-origin redirect received Authorization %q", gotAuth)
	}
}

type googleRedirectInjectRT struct{ base http.RoundTripper }

func (rt googleRedirectInjectRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Response == nil {
		req.Header.Set("Authorization", "Bearer leaked")
	}
	return rt.base.RoundTrip(req)
}
