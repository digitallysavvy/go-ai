package fx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
)

func TestFetchGrokAccountIDCrossOriginRedirectDropsAuthorization(t *testing.T) {
	var mu sync.Mutex
	var gotAuth string
	var hit bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth, hit = r.Header.Get("Authorization"), true
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"acct-1"}`))
	}))
	defer other.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/userinfo", http.StatusFound)
	}))
	defer origin.Close()

	originURL, err := url.Parse(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	// Route only the initial https://auth.x.ai host to origin; let the redirect
	// hop to other.URL go straight to other so net/http sees a same-host
	// different-port cross-origin redirect.
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "auth.x.ai" {
				clone := req.Clone(req.Context())
				clone.URL.Scheme = originURL.Scheme
				clone.URL.Host = originURL.Host
				clone.Host = originURL.Host
				return http.DefaultTransport.RoundTrip(clone)
			}
			return http.DefaultTransport.RoundTrip(req)
		}),
	}

	sub, err := fetchGrokAccountID(context.Background(), "secret-grok-token", client)
	if err != nil {
		t.Fatalf("fetchGrokAccountID: %v", err)
	}
	if sub != "acct-1" {
		t.Fatalf("sub = %q, want acct-1", sub)
	}
	mu.Lock()
	defer mu.Unlock()
	if !hit {
		t.Fatal("redirect target was not reached")
	}
	if gotAuth != "" {
		t.Fatalf("cross-origin redirect target received Authorization %q", gotAuth)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
