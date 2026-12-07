package youcom

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestExecuteYouAPICrossOriginRedirectDropsAuthHeaders(t *testing.T) {
	var mu sync.Mutex
	var gotAuth string
	var hit bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth, hit = r.Header.Get("Authorization"), true
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer other.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/search", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	baseClient := &http.Client{
		Transport: youRedirectInjectRT{base: http.DefaultTransport},
	}
	_, err := executeYouAPI(context.Background(), YouToolsConfig{
		APIKey:     "ydc-test-key",
		BaseURL:    origin.URL,
		HTTPClient: baseClient,
	}, endpointSearch, map[string]interface{}{"query": "go"})
	if err != nil {
		t.Fatalf("executeYouAPI: %v", err)
	}
	if baseClient.CheckRedirect != nil {
		t.Fatal("caller HTTPClient.CheckRedirect was mutated")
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

type youRedirectInjectRT struct{ base http.RoundTripper }

func (rt youRedirectInjectRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Response == nil {
		req.Header.Set("Authorization", "Bearer leaked")
	}
	return rt.base.RoundTrip(req)
}
