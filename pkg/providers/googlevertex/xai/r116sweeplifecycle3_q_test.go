package xai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep-lifecycle3 (Q): Provider.resolve builds the client lazily
// (ready); the cells cover the exit of each resolve outcome and the caller's
// AuthToken callback.

// A failed resolve (no project) is not cached: setting the environment later
// makes the next model succeed, and the first success is cached for good.
func TestR116SL3QProviderResolveFailureNotCachedSuccessIsCached(t *testing.T) {
	t.Setenv("GOOGLE_VERTEX_PROJECT", "")
	t.Setenv("GOOGLE_VERTEX_LOCATION", "")
	p, err := New(Config{AccessToken: "t"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := p.LanguageModel("grok"); err == nil {
			t.Fatalf("attempt %d: want a missing project error", i)
		}
	}
	if p.ready {
		t.Fatal("a failed resolve marked the provider ready")
	}
	t.Setenv("GOOGLE_VERTEX_PROJECT", "proj-a")
	if _, err := p.LanguageModel("grok"); err != nil {
		t.Fatalf("after the environment was set: %v", err)
	}
	c1 := p.resolvedConfig()
	t.Setenv("GOOGLE_VERTEX_PROJECT", "proj-b")
	if c2 := p.resolvedConfig(); c2.BaseURL != c1.BaseURL {
		t.Fatalf("the resolved config changed after ready: %q then %q", c1.BaseURL, c2.BaseURL)
	}
}

// Concurrent first calls (success and failure) share one resolve: one client.
func TestR116SL3QProviderResolveConcurrent(t *testing.T) {
	p, _ := New(Config{BaseURL: "http://h.invalid/x/", AccessToken: "t"})
	var wg sync.WaitGroup
	clients := make([]any, 32)
	for i := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, c, err := p.resolve()
			if err != nil {
				t.Error(err)
			}
			clients[i] = c
		}()
	}
	wg.Wait()
	for i := range clients {
		if clients[i] != clients[0] {
			t.Fatalf("resolve built more than one client (index %d)", i)
		}
	}
	// failure path under concurrency: no deadlock, every caller gets the error
	t.Setenv("GOOGLE_VERTEX_PROJECT", "")
	q, _ := New(Config{})
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := q.resolve(); err == nil {
				t.Error("want the missing project error")
			}
		}()
	}
	wg.Wait()
}

var r116sl3qCBTable = cbcell.Table{
	"Config": {Zero: Config{}, Run: func(_ *testing.T, plug func(interface{})) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = fmt.Sprint("recovered in the caller: ", r)
			}
		}()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"x"},"finish_reason":"stop"}]}`))
		}))
		defer srv.Close()
		cfg := Config{BaseURL: srv.URL, Project: "p"}
		plug(&cfg)
		p, err := New(cfg)
		if err != nil {
			return "error: " + err.Error()
		}
		m, err := p.LanguageModel("grok")
		if err != nil {
			return "error: " + err.Error()
		}
		_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}})
		return fmt.Sprint("returned, err=", err)
	}},
}

func TestR116SL3QCallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3qCBTable) }
func TestR116SL3QCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3qCBTable, "TestR116SL3QCallbackCellChild")
}
func TestR116SL3QCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3qCBTable, map[string]string{})
}
