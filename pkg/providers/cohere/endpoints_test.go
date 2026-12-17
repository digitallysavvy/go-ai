package cohere

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Chat, embed and rerank use the v2 API through the default base URL, which
// carries /v2 (TS); a custom base URL is used as given.
func TestEndpointsUseV2(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v2/embed":
			_, _ = w.Write([]byte(`{"embeddings":{"float":[[0.1,0.2]]},"meta":{"billed_units":{"input_tokens":1}}}`))
		case "/v2/rerank":
			_, _ = w.Write([]byte(`{"id":"r","results":[{"index":0,"relevance_score":0.5}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL + "/v2"})
	em, err := p.EmbeddingModel("embed-v4.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := em.DoEmbed(context.Background(), "hi", nil); err != nil {
		t.Fatalf("embed: %v", err)
	}
	rm, err := p.RerankingModel("rerank-v3.5")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rm.DoRerank(context.Background(), &provider.RerankOptions{Query: "q", Documents: []string{"a"}}); err != nil {
		t.Fatalf("rerank: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 2 || paths[0] != "/v2/embed" || paths[1] != "/v2/rerank" {
		t.Fatalf("paths = %v", paths)
	}
	if DefaultBaseURL != "https://api.cohere.com/v2" {
		t.Fatalf("DefaultBaseURL = %q", DefaultBaseURL)
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                              DefaultBaseURL,
		"https://api.cohere.com":        "https://api.cohere.com",
		"https://api.cohere.com/":       "https://api.cohere.com",
		"https://api.cohere.com/v2":     "https://api.cohere.com/v2",
		"https://gw.example/cohere":     "https://gw.example/cohere",
		"https://gw.example/cohere/v2/": "https://gw.example/cohere/v2",
	} {
		if got := normalizeBaseURL(in); got != want {
			t.Errorf("normalizeBaseURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ruling 19: a custom base URL is requested as given; no /v2 is added.
func TestCustomBaseURLIsUsedAsGiven(t *testing.T) {
	for base, want := range map[string]string{
		"/proxy/v9": "/proxy/v9/embed", "": "/embed", "/proxy/v9/": "/proxy/v9/embed", "/v2": "/v2/embed",
	} {
		var path string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"embeddings":{"float":[[0.1]]}}`))
		}))
		p := New(Config{APIKey: "k", BaseURL: srv.URL + base})
		em, _ := p.EmbeddingModel("embed-v4.0")
		_, _ = em.DoEmbed(context.Background(), "hi", nil)
		srv.Close()
		if path != want {
			t.Fatalf("base %q: path = %q, want %q", base, path, want)
		}
	}
}
