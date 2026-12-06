package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// queryCapture records the path and raw query of every request.
type queryCapture struct {
	mu    sync.Mutex
	paths []string
}

func (c *queryCapture) handler(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.paths = append(c.paths, r.URL.Path+"?"+r.URL.RawQuery)
		c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

// TS: packages/openai-compatible/src/openai-compatible-provider.test.ts :: OpenAICompatibleProvider > createOpenAICompatible > should create provider with correct configuration
//
// TS queryParams reach every model's URL (chat, completion, embedding,
// image). Go carries one query field per model kind; the embedding model had
// none, so its URL went out without the query.
func TestTSOpenAICompatibleEmbeddingURLCarriesQuery(t *testing.T) {
	cap := &queryCapture{}
	srv := httptest.NewServer(cap.handler(`{"data":[{"embedding":[0.1],"index":0}],"usage":{"prompt_tokens":1,"total_tokens":1}}`))
	defer srv.Close()
	p := New(Config{APIKey: "test-key", BaseURL: srv.URL, OpenAICompatible: true, Name: "test-provider",
		EmbeddingQuery: map[string]string{"Custom-Param": "value"}})
	m, err := p.EmbeddingModel("embed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoEmbedMany(context.Background(), []string{"hi"}, &provider.EmbedModelOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(cap.paths) != 1 || cap.paths[0] != "/embeddings?Custom-Param=value" {
		t.Fatalf("request = %v, want /embeddings?Custom-Param=value", cap.paths)
	}
}

// TS has ONE queryParams for every model URL. Config.Query is that setting: it
// reaches every kind (including the Responses model, the default language
// model, and the embeddings URL); a per-kind field extends it key by key and
// wins for a key set in both. Keys are written sorted (TS keeps insertion
// order, which a Go map cannot).
func TestTSOpenAICompatibleGeneralQueryReachesEveryKind(t *testing.T) {
	general := map[string]string{"a": "1", "b": "2"}
	kindQ := map[string]string{"b": "9", "c": "3"}
	for _, withKind := range []bool{false, true} {
		want := "a=1&b=2"
		cfg := Config{APIKey: "test-key", OpenAICompatible: true, Name: "test-provider", Query: general}
		if withKind {
			want = "a=1&b=9&c=3"
			cfg.ChatQuery, cfg.CompletionQuery, cfg.EmbeddingQuery = kindQ, kindQ, kindQ
			cfg.ImageQuery, cfg.AudioQuery, cfg.ResponsesQuery = kindQ, kindQ, kindQ
		}
		cap := &queryCapture{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cap.mu.Lock()
			cap.paths = append(cap.paths, r.URL.Path+"?"+r.URL.RawQuery)
			cap.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/chat/completions":
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`))
			case "/completions":
				_, _ = w.Write([]byte(`{"choices":[{"text":"x","finish_reason":"stop"}]}`))
			case "/embeddings":
				_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1],"index":0}],"usage":{"prompt_tokens":1,"total_tokens":1}}`))
			case "/images/generations":
				_, _ = w.Write([]byte(`{"data":[{"b64_json":"AQI="}]}`))
			case "/audio/speech":
				w.Header().Set("Content-Type", "audio/mpeg")
				_, _ = w.Write([]byte{1, 2})
			case "/responses":
				_, _ = w.Write([]byte(`{"id":"r","output":[],"status":"completed"}`))
			default:
				_, _ = w.Write([]byte(`{"text":"x"}`))
			}
		}))
		cfg.BaseURL = srv.URL
		p := New(cfg)
		ctx := context.Background()
		prompt := types.Prompt{Text: "Hello"}

		lm, _ := p.LanguageModel("m") // the Responses model
		_, _ = lm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt})
		chat, _ := p.ChatModel("m")
		if _, err := chat.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt}); err != nil {
			t.Fatalf("chat: %v", err)
		}
		comp, _ := p.CompletionModel("m")
		if _, err := comp.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt}); err != nil {
			t.Fatalf("completion: %v", err)
		}
		emb, _ := p.EmbeddingModel("m")
		if _, err := emb.DoEmbedMany(ctx, []string{"hi"}, &provider.EmbedModelOptions{}); err != nil {
			t.Fatalf("embedding: %v", err)
		}
		img, _ := p.ImageModel("m")
		if _, err := img.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a"}); err != nil {
			t.Fatalf("image: %v", err)
		}
		sp, _ := p.SpeechModel("m")
		if _, err := sp.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "a", Voice: "alloy"}); err != nil {
			t.Fatalf("speech: %v", err)
		}
		tr, _ := p.TranscriptionModel("m")
		if _, err := tr.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}}); err != nil {
			t.Fatalf("transcription: %v", err)
		}
		srv.Close()
		wantPaths := []string{"/responses", "/chat/completions", "/completions", "/embeddings", "/images/generations", "/audio/speech", "/audio/transcriptions"}
		if len(cap.paths) != len(wantPaths) {
			t.Fatalf("withKind=%v: requests = %v", withKind, cap.paths)
		}
		for i, w := range wantPaths {
			if cap.paths[i] != w+"?"+want {
				t.Errorf("withKind=%v: request %d = %q, want %s?%s", withKind, i, cap.paths[i], w, want)
			}
		}
		if len(general) != 2 || general["b"] != "2" {
			t.Fatal("the caller's map was changed")
		}
	}
}
