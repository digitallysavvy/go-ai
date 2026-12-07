package grokbuild

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestDiscoverTokenEndpointCrossOriginRedirectDropsCredentials(t *testing.T) {
	var mu sync.Mutex
	var gotProxyAuth string
	var hit bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotProxyAuth, hit = r.Header.Get("Proxy-Authorization"), true
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token_endpoint":"https://auth.x.ai/oauth2/token"}`))
	}))
	defer other.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/.well-known/openid-configuration", http.StatusFound)
	}))
	defer origin.Close()

	// Verify caller's client is not mutated and WithFetchRedirects applies.
	baseClient := &http.Client{
		Transport: grokRedirectInjectRT{base: http.DefaultTransport},
	}
	endpoint, err := discoverTokenEndpoint(context.Background(), origin.URL, baseClient)
	if err != nil {
		t.Fatalf("discoverTokenEndpoint: %v", err)
	}
	if endpoint != "https://auth.x.ai/oauth2/token" {
		t.Fatalf("endpoint = %q", endpoint)
	}
	if baseClient.CheckRedirect != nil {
		t.Fatal("caller HTTPClient.CheckRedirect was mutated")
	}
	mu.Lock()
	defer mu.Unlock()
	if !hit {
		t.Fatal("redirect target was not reached")
	}
	if gotProxyAuth != "" {
		t.Fatalf("cross-origin redirect received Proxy-Authorization %q", gotProxyAuth)
	}
}

type grokRedirectInjectRT struct{ base http.RoundTripper }

func (rt grokRedirectInjectRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Response == nil {
		req.Header.Set("Proxy-Authorization", "Basic c2VjcmV0")
	}
	return rt.base.RoundTrip(req)
}
