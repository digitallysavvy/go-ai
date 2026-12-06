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

// Every other model kind of the same provider sends its query too (the
// embedding model was the only one without a query field).
func TestTSOpenAICompatibleEveryModelKindCarriesQuery(t *testing.T) {
	q := map[string]string{"Custom-Param": "value"}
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
		case "/images/generations":
			_, _ = w.Write([]byte(`{"data":[{"b64_json":"AQI="}]}`))
		case "/audio/speech":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte{1, 2})
		default:
			_, _ = w.Write([]byte(`{"text":"x"}`))
		}
	}))
	defer srv.Close()
	p := New(Config{APIKey: "test-key", BaseURL: srv.URL, OpenAICompatible: true, Name: "test-provider",
		ChatQuery: q, CompletionQuery: q, ImageQuery: q, AudioQuery: q})
	ctx := context.Background()

	chat, _ := p.ChatModel("m")
	if _, err := chat.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}}); err != nil {
		t.Fatalf("chat: %v", err)
	}
	comp, _ := p.CompletionModel("m")
	if _, err := comp.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}}); err != nil {
		t.Fatalf("completion: %v", err)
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
	want := []string{"/chat/completions", "/completions", "/images/generations", "/audio/speech", "/audio/transcriptions"}
	if len(cap.paths) != len(want) {
		t.Fatalf("requests = %v", cap.paths)
	}
	for i, w := range want {
		if cap.paths[i] != w+"?Custom-Param=value" {
			t.Errorf("request %d = %q, want %s?Custom-Param=value", i, cap.paths[i], w)
		}
	}
}
