package deepinfra

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type tsPortCall struct {
	path    string
	headers http.Header
	body    map[string]interface{}
}

func tsPortServer(t *testing.T, respond func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, func() []tsPortCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []tsPortCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, tsPortCall{r.URL.Path, r.Header.Clone(), body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		respond(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []tsPortCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]tsPortCall(nil), calls...)
	}
}

const tsPortChatOK = `{"id":"c1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"Hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

func tsPortChat(t *testing.T, p *Provider) {
	t.Helper()
	m, err := p.LanguageModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > createDeepInfra > should create a DeepInfraProvider instance with default options
func TestTSPortProviderDefaultOptionsReadTheEnvKey(t *testing.T) {
	t.Setenv("DEEPINFRA_API_KEY", "env-key")
	srv, calls := tsPortServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(tsPortChatOK)) })
	tsPortChat(t, New(Config{BaseURL: srv.URL}))
	if got := calls()[0].headers.Get("Authorization"); got != "Bearer env-key" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > createDeepInfra > should create a DeepInfraProvider instance with custom options
func TestTSPortProviderCustomOptions(t *testing.T) {
	t.Setenv("DEEPINFRA_API_KEY", "env-key")
	srv, calls := tsPortServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(tsPortChatOK)) })
	tsPortChat(t, New(Config{APIKey: "custom-key", BaseURL: srv.URL, Headers: map[string]string{"Custom-Header": "value"}}))
	c := calls()[0]
	if c.headers.Get("Authorization") != "Bearer custom-key" || c.headers.Get("Custom-Header") != "value" {
		t.Fatalf("headers = %v", c.headers)
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > chatModel > should construct a chat model with correct configuration
func TestTSPortProviderChatModelID(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("deepinfra-chat-model")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "deepinfra.chat" || m.ModelID() != "deepinfra-chat-model" {
		t.Fatalf("%q %q", m.Provider(), m.ModelID())
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > completionModel > should construct a completion model with correct configuration
func TestTSPortProviderCompletionModel(t *testing.T) {
	srv, calls := tsPortServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"c1","object":"text_completion","model":"m","choices":[{"index":0,"text":"Hi","finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	})
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).CompletionModel("deepinfra-completion-model")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "deepinfra.completion" || m.ModelID() != "deepinfra-completion-model" {
		t.Fatalf("%q %q", m.Provider(), m.ModelID())
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if calls()[0].path != "/completions" {
		t.Fatalf("path = %q", calls()[0].path)
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > embeddingModel > should construct a text embedding model with correct configuration
func TestTSPortProviderEmbeddingModel(t *testing.T) {
	srv, calls := tsPortServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5,0.25]}],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`))
	})
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).EmbeddingModel("deepinfra-embedding-model")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "deepinfra.embedding" || m.ModelID() != "deepinfra-embedding-model" {
		t.Fatalf("%q %q", m.Provider(), m.ModelID())
	}
	res, err := m.DoEmbed(context.Background(), "hello", nil)
	if err != nil || len(res.Embedding) != 2 || calls()[0].path != "/embeddings" {
		t.Fatalf("err = %v, result = %+v, calls = %+v", err, res, calls())
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > image > should construct an image model with correct configuration
func TestTSPortProviderImageModelConfiguration(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).ImageModel("deepinfra-image-model")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "deepinfra.image" || m.ModelID() != "deepinfra-image-model" {
		t.Fatalf("%q %q", m.Provider(), m.ModelID())
	}
	if got := deriveDeepInfraImageBaseURL(DefaultBaseURL); got != "https://api.deepinfra.com/v1/inference" {
		t.Fatalf("default image base URL = %q", got)
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > image > should use default settings when none provided
func TestTSPortProviderImageModelDefaults(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).ImageModel("deepinfra-image-model")
	if err != nil || m == nil {
		t.Fatalf("model = %v, err = %v", m, err)
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > image > should respect custom baseURL
func TestTSPortProviderImageCustomBaseURL(t *testing.T) {
	srv, calls := tsPortServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"images":["data:image/png;base64,AAAA"]}`))
	})
	for i, base := range []string{srv.URL + "/openai", srv.URL} {
		m, err := New(Config{APIKey: "k", BaseURL: base}).ImageModel("deepinfra-image-model")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"}); err != nil {
			t.Fatal(err)
		}
		if calls()[i].path != "/inference/deepinfra-image-model" {
			t.Fatalf("base %q: path = %q", base, calls()[i].path)
		}
	}
}

// TS: packages/deepinfra/src/deepinfra-provider.test.ts :: DeepInfraProvider > chatModel > should set supportsStructuredOutputs so response_format json_schema is forwarded
func TestTSPortProviderChatForwardsJSONSchema(t *testing.T) {
	srv, calls := tsPortServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(tsPortChatOK)) })
	m, _ := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("test-model")
	schema := map[string]interface{}{"type": "object"}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: schema}}); err != nil {
		t.Fatal(err)
	}
	rf, _ := calls()[0].body["response_format"].(map[string]interface{})
	if rf["type"] != "json_schema" {
		t.Fatalf("response_format = %v", rf)
	}
}

// TS: packages/deepinfra/src/deepinfra-image-model.test.ts :: DeepInfraImageModel > constructor > should expose correct provider and model information
func TestTSPortImageModelInfo(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).ImageModel("stability-ai/sdxl")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "deepinfra.image" || m.ModelID() != "stability-ai/sdxl" || m.SpecificationVersion() != "v4" {
		t.Fatalf("%q %q %q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
}

// TS: packages/deepinfra/src/deepinfra-image-model.test.ts :: DeepInfraImageModel > doGenerate > should respect the abort signal
func TestTSPortImageRespectsAbort(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)
	m, _ := New(Config{APIKey: "k", BaseURL: srv.URL + "/openai"}).ImageModel("stability-ai/sdxl")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat"})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected an error")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("DoGenerate did not return after cancellation")
	}
}

func tsPortUsage(t *testing.T, modelID, usage string) types.Usage {
	t.Helper()
	srv, _ := tsPortServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"test-id","object":"chat.completion","created":1234567890,"model":"` + modelID + `","choices":[{"index":0,"message":{"role":"assistant","content":"Test response"},"finish_reason":"stop"}],"usage":` + usage + `}`))
	})
	m, _ := New(Config{APIKey: "test-key", BaseURL: srv.URL}).LanguageModel(modelID)
	res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Test prompt"}})
	if err != nil {
		t.Fatal(err)
	}
	return res.Usage
}

// TS: packages/deepinfra/src/deepinfra-chat-language-model.test.ts :: DeepInfraChatLanguageModel > usage calculation > should fix incorrect completion_tokens for gemini/gemma models when reasoning_tokens > completion_tokens
func TestTSPortChatFixesGeminiGemmaUsage(t *testing.T) {
	u := tsPortUsage(t, "google/gemma-2-9b-it", `{"prompt_tokens":19,"completion_tokens":84,"total_tokens":1184,"prompt_tokens_details":null,"completion_tokens_details":{"reasoning_tokens":1081}}`)
	if u.OutputTokens == nil || *u.OutputTokens != 1165 || u.OutputDetails == nil || u.OutputDetails.TextTokens == nil || *u.OutputDetails.TextTokens != 84 || u.OutputDetails.ReasoningTokens == nil || *u.OutputDetails.ReasoningTokens != 1081 {
		t.Fatalf("usage = %+v details = %+v", u, u.OutputDetails)
	}
}

// TS: packages/deepinfra/src/deepinfra-chat-language-model.test.ts :: DeepInfraChatLanguageModel > usage calculation > should not modify usage for non-gemini models with correct data
func TestTSPortChatLeavesCorrectUsageAlone(t *testing.T) {
	u := tsPortUsage(t, "mistralai/Mixtral-8x7B-Instruct-v0.1", `{"prompt_tokens":18,"completion_tokens":475,"total_tokens":493,"prompt_tokens_details":null}`)
	if u.OutputTokens == nil || *u.OutputTokens != 475 || u.OutputDetails == nil || u.OutputDetails.TextTokens == nil || *u.OutputDetails.TextTokens != 475 {
		t.Fatalf("usage = %+v details = %+v", u, u.OutputDetails)
	}
	if r := u.OutputDetails.ReasoningTokens; r != nil && *r != 0 {
		t.Fatalf("reasoning = %d", *r)
	}
}
