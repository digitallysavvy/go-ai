package together

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// tsHeaderRT records the headers and URL of every request and fails it, which
// is all the provider tests below need.
type tsHeaderRT struct {
	mu      sync.Mutex
	headers []http.Header
	urls    []string
}

func (r *tsHeaderRT) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.headers = append(r.headers, req.Header.Clone())
	r.urls = append(r.urls, req.URL.String())
	r.mu.Unlock()
	return nil, errors.New("stop")
}

func tsChatRequest(t *testing.T, cfg Config) (*tsHeaderRT, string) {
	t.Helper()
	rt := &tsHeaderRT{}
	cfg.HTTPClient = &http.Client{Transport: rt}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	m, err := New(cfg).LanguageModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: asGivenPrompt})
	if len(rt.headers) == 0 {
		t.Fatal("no request was sent")
	}
	return rt, logged.String()
}

func tsClearTogetherEnv(t *testing.T) {
	t.Setenv("TOGETHER_API_KEY", "")
	t.Setenv("TOGETHER_AI_API_KEY", "")
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > createTogetherAI > should create a TogetherAIProvider instance with default options
func TestTSPortTogetherDefaultOptions(t *testing.T) {
	tsClearTogetherEnv(t)
	t.Setenv("TOGETHER_API_KEY", "env-key")
	rt, _ := tsChatRequest(t, Config{})
	if got := rt.headers[0].Get("Authorization"); got != "Bearer env-key" {
		t.Fatalf("Authorization = %q", got)
	}
	if rt.urls[0] != "https://api.together.xyz/v1/chat/completions" {
		t.Fatalf("url = %q", rt.urls[0])
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > createTogetherAI > should create a TogetherAIProvider instance with custom options
func TestTSPortTogetherCustomOptions(t *testing.T) {
	tsClearTogetherEnv(t)
	rt, _ := tsChatRequest(t, Config{APIKey: "custom-key", BaseURL: "https://custom.url", Headers: map[string]string{"Custom-Header": "value"}})
	h := rt.headers[0]
	if h.Get("Authorization") != "Bearer custom-key" || h.Get("Custom-Header") != "value" || rt.urls[0] != "https://custom.url/chat/completions" {
		t.Fatalf("headers %v url %q", h, rt.urls[0])
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > createTogetherAI > should fall back to TOGETHER_AI_API_KEY with deprecation warning
func TestTSPortTogetherFallsBackToDeprecatedKey(t *testing.T) {
	tsClearTogetherEnv(t)
	t.Setenv("TOGETHER_AI_API_KEY", "old-key")
	rt, logged := tsChatRequest(t, Config{})
	if got := rt.headers[0].Get("Authorization"); got != "Bearer old-key" {
		t.Fatalf("Authorization = %q", got)
	}
	if !strings.Contains(logged, "TOGETHER_AI_API_KEY is deprecated and will be removed in a future release. Please use TOGETHER_API_KEY instead.") {
		t.Fatalf("deprecation warning missing: %q", logged)
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > createTogetherAI > should prefer TOGETHER_API_KEY over TOGETHER_AI_API_KEY
func TestTSPortTogetherPrefersPrimaryEnvKey(t *testing.T) {
	tsClearTogetherEnv(t)
	t.Setenv("TOGETHER_API_KEY", "new-key")
	t.Setenv("TOGETHER_AI_API_KEY", "old-key")
	rt, logged := tsChatRequest(t, Config{})
	if got := rt.headers[0].Get("Authorization"); got != "Bearer new-key" || logged != "" {
		t.Fatalf("Authorization = %q, logged %q", got, logged)
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > createTogetherAI > should prefer explicit apiKey over TOGETHER_AI_API_KEY
func TestTSPortTogetherPrefersExplicitKey(t *testing.T) {
	tsClearTogetherEnv(t)
	t.Setenv("TOGETHER_AI_API_KEY", "old-key")
	rt, logged := tsChatRequest(t, Config{APIKey: "explicit-key"})
	if got := rt.headers[0].Get("Authorization"); got != "Bearer explicit-key" || logged != "" {
		t.Fatalf("Authorization = %q, logged %q", got, logged)
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > createTogetherAI > should return a chat model when called as a function
func TestTSPortTogetherLanguageModelIsAChatModel(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("foo-model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*LanguageModel); !ok || m.Provider() != "togetherai.chat" || m.ModelID() != "foo-model-id" {
		t.Fatalf("model = %T %q %q", m, m.Provider(), m.ModelID())
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > chatModel > should construct a chat model with correct configuration
func TestTSPortTogetherChatModelConfiguration(t *testing.T) {
	m := NewLanguageModel(New(Config{APIKey: "k"}), "together-chat-model")
	if m.Provider() != "togetherai.chat" || m.ModelID() != "together-chat-model" {
		t.Fatalf("provider %q model %q", m.Provider(), m.ModelID())
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > completionModel > should construct a completion model with correct configuration
func TestTSPortTogetherCompletionModelConfiguration(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).CompletionModel("together-completion-model")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "togetherai.completion" || m.ModelID() != "together-completion-model" {
		t.Fatalf("provider %q model %q", m.Provider(), m.ModelID())
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > completionModel > should set includeUsage so streaming responses report token usage
func TestTSPortTogetherCompletionIncludesUsage(t *testing.T) {
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = tsDecode(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).CompletionModel("together-completion-model")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: asGivenPrompt})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := stream.Next(); err != nil {
			break
		}
	}
	_ = stream.Close()
	opts, _ := body["stream_options"].(map[string]interface{})
	if opts["include_usage"] != true {
		t.Fatalf("stream_options = %#v", body["stream_options"])
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > embeddingModel > should construct a text embedding model with correct configuration
func TestTSPortTogetherEmbeddingModelConfiguration(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).EmbeddingModel("together-embedding-model")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "togetherai.embedding" || m.ModelID() != "together-embedding-model" {
		t.Fatalf("provider %q model %q", m.Provider(), m.ModelID())
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > image > should construct an image model with correct configuration
func TestTSPortTogetherImageModelConfiguration(t *testing.T) {
	rt := &tsHeaderRT{}
	m, err := New(Config{APIKey: "k", HTTPClient: &http.Client{Transport: rt}}).ImageModel("stabilityai/stable-diffusion-xl")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
	if m.Provider() != "togetherai.image" || len(rt.urls) == 0 || rt.urls[0] != "https://api.together.xyz/v1/images/generations" {
		t.Fatalf("provider %q urls %v", m.Provider(), rt.urls)
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > image > should pass custom baseURL to image model
func TestTSPortTogetherImageCustomBaseURL(t *testing.T) {
	rt := &tsHeaderRT{}
	m, err := New(Config{APIKey: "k", BaseURL: "https://custom.url/", HTTPClient: &http.Client{Transport: rt}}).ImageModel("stabilityai/stable-diffusion-xl")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
	if len(rt.urls) == 0 || rt.urls[0] != "https://custom.url/images/generations" {
		t.Fatalf("urls %v", rt.urls)
	}
}

// TS: packages/togetherai/src/togetherai-provider.test.ts :: TogetherAIProvider > rerankingModel > should construct a reranking model with correct configuration
func TestTSPortTogetherRerankingModelConfiguration(t *testing.T) {
	rt := &tsHeaderRT{}
	m, err := New(Config{APIKey: "k", HTTPClient: &http.Client{Transport: rt}}).RerankingModel("Salesforce/Llama-Rank-v1")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoRerank(context.Background(), &provider.RerankOptions{Query: "q", Documents: []string{"a"}})
	if m.Provider() != "togetherai.reranking" || len(rt.urls) == 0 || rt.urls[0] != "https://api.together.xyz/v1/rerank" {
		t.Fatalf("provider %q urls %v", m.Provider(), rt.urls)
	}
}

// TS: packages/togetherai/src/togetherai-image-model.test.ts :: constructor > should expose correct provider and model information
func TestTSPortTogetherImageModelMetadata(t *testing.T) {
	m := NewImageModel(New(Config{APIKey: "k"}), "stabilityai/stable-diffusion-xl")
	if m.ModelID() != "stabilityai/stable-diffusion-xl" || m.SpecificationVersion() != "v4" || m.MaxImagesPerCall() != 1 {
		t.Fatalf("model %q spec %q max %d", m.ModelID(), m.SpecificationVersion(), m.MaxImagesPerCall())
	}
}

// TS: packages/togetherai/src/togetherai-image-model.test.ts :: doGenerate > should respect the abort signal
func TestTSPortTogetherImageRespectsAbort(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := NewImageModel(New(Config{APIKey: "k"}), "stabilityai/stable-diffusion-xl")
	if _, err := m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "x"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// TS: packages/togetherai/src/togetherai-image-model.test.ts :: capabilities > advertises file=$supportsFileInputs and mask=$supportsMaskInputs for $modelId
func TestTSPortTogetherImageCapabilities(t *testing.T) {
	yes, no := true, false
	type row struct {
		id         string
		file, mask *bool
	}
	rows := []row{{"black-forest-labs/FLUX.1-kontext-pro", &yes, &no}}
	for _, id := range []string{"black-forest-labs/FLUX.1-kontext-max", "black-forest-labs/FLUX.1-kontext-dev", "black-forest-labs/FLUX.1-canny", "black-forest-labs/FLUX.1-depth", "black-forest-labs/FLUX.1-redux", "black-forest-labs/FLUX.2-pro", "black-forest-labs/FLUX.2-flex"} {
		rows = append(rows, row{id, &yes, &no})
	}
	rows = append(rows, row{"black-forest-labs/FLUX.1-schnell", &no, &no}, row{"black-forest-labs/FLUX.2-dev", &no, &no}, row{"google/gemini-3-pro-image", &no, &no})
	for _, id := range []string{"black-forest-labs/custom-model", "stabilityai/custom-model", "black-forest-labs/FLUX.1-kontext-custom", "custom/FLUX.1-kontext-pro", "black-forest-labs/FLUX.2-custom", "google/gemini-custom"} {
		rows = append(rows, row{id, nil, nil})
	}
	for _, r := range rows {
		m := NewImageModel(New(Config{APIKey: "k"}), r.id)
		if !reflect.DeepEqual(m.SupportsFileInputs(), r.file) || !reflect.DeepEqual(m.SupportsMaskInputs(), r.mask) {
			t.Errorf("%s: file %v mask %v", r.id, m.SupportsFileInputs(), m.SupportsMaskInputs())
		}
	}
}

func tsDecode(raw []byte) map[string]interface{} {
	var out map[string]interface{}
	_ = json.Unmarshal(raw, &out)
	return out
}
