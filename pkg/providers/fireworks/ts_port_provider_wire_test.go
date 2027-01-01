package fireworks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// twRecorder is an http.Client transport that records requests and answers
// with a fixed body, so provider wiring is observed on the wire.
type twRecorder struct {
	mu     sync.Mutex
	url    string
	header http.Header
	body   map[string]interface{}
}

type twRT func(*http.Request) (*http.Response, error)

func (f twRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func twClient(rec *twRecorder, ctype, answer string) *http.Client {
	return &http.Client{Transport: twRT(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.url, rec.header = r.URL.String(), r.Header.Clone()
		rec.body = nil
		_ = json.Unmarshal(raw, &rec.body)
		rec.mu.Unlock()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {ctype}}, Body: io.NopCloser(strings.NewReader(answer))}, nil
	})}
}

const twChatOK = `{"choices":[{"index":0,"message":{"role":"assistant","content":"Hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

func twPrepare(t *testing.T, modelID string, opts *provider.GenerateOptions) (map[string]interface{}, []types.Warning) {
	t.Helper()
	m := NewLanguageModel(New(Config{APIKey: "test-key"}), modelID)
	opts.Prompt = types.Prompt{Text: "Hello"}
	body, warnings, err := m.PrepareRequest(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return body, warnings
}

func twFW(kv map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"fireworks": kv}
}

func twJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func twHasKey(m map[string]interface{}, k string) bool { _, ok := m[k]; return ok }

// TS: packages/fireworks/src/fireworks-chat-language-model.test.ts :: Fireworks chat prepareRequest > should apply the Fireworks request body transform
func TestTSPortPrepareRequestAppliesTransform(t *testing.T) {
	body, _ := twPrepare(t, "accounts/fireworks/models/gpt-oss-120b", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{
		"promptCacheKey": "cache-key", "serviceTier": "priority",
		"thinking": map[string]interface{}{"type": "enabled", "budgetTokens": 1024}, "reasoningHistory": "interleaved",
	})})
	if body["prompt_cache_key"] != "cache-key" || body["service_tier"] != "priority" || body["reasoning_history"] != "interleaved" ||
		twJSON(body["thinking"]) != `{"budget_tokens":1024,"type":"enabled"}` {
		t.Fatalf("body = %#v", body)
	}
	for _, k := range []string{"promptCacheKey", "serviceTier", "reasoningHistory"} {
		if twHasKey(body, k) {
			t.Errorf("body has %s", k)
		}
	}
}

// TS: packages/fireworks/src/fireworks-chat-language-model.test.ts :: Fireworks chat prepareRequest > should map reasoning with the compatibility warning
func TestTSPortPrepareRequestMapsReasoning(t *testing.T) {
	none := types.ReasoningNone
	body, warnings := twPrepare(t, "accounts/fireworks/models/gpt-oss-120b", &provider.GenerateOptions{Reasoning: &none})
	want := []types.Warning{{Type: "compatibility", Feature: "reasoning", Details: `reasoning "none" is not directly supported by this model. mapped to effort "minimal".`}}
	if body["reasoning_effort"] != "minimal" || !reflect.DeepEqual(warnings, want) {
		t.Fatalf("reasoning_effort = %v, warnings = %#v", body["reasoning_effort"], warnings)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should map top-level reasoning for %s from %s to reasoning_effort %s
func TestTSPortProviderMapsTopLevelReasoning(t *testing.T) {
	for _, tc := range []struct {
		model, reasoning, effort string
		warn                     bool
	}{
		{"test-model", "none", "none", false},
		{"test-model", "minimal", "minimal", false},
		{"test-model", "xhigh", "xhigh", false},
		{"test-model", "max", "max", false},
		{"accounts/fireworks/models/kimi-k3", "max", "max", false},
		{"accounts/fireworks/models/gpt-oss-120b", "none", "minimal", true},
		{"accounts/fireworks/models/glm-5p3", "none", "minimal", true},
		{"accounts/fireworks/routers/glm-5p3-fast", "none", "minimal", true},
		{"accounts/fireworks/models/muse-spark-open", "none", "minimal", true},
		{"accounts/fireworks/models/nemotron-3-ultra-nvfp4", "minimal", "low", true},
		{"accounts/fireworks/models/inkling", "minimal", "low", true},
	} {
		t.Run(tc.model+"/"+tc.reasoning, func(t *testing.T) {
			level := types.ReasoningLevel(tc.reasoning)
			body, warnings := twPrepare(t, tc.model, &provider.GenerateOptions{Reasoning: &level})
			var want []types.Warning
			if tc.warn {
				want = []types.Warning{{Type: "compatibility", Feature: "reasoning", Details: `reasoning "` + tc.reasoning + `" is not directly supported by this model. mapped to effort "` + tc.effort + `".`}}
			}
			if body["reasoning_effort"] != tc.effort || len(warnings) != len(want) || (tc.warn && !reflect.DeepEqual(warnings, want)) {
				t.Fatalf("reasoning_effort = %v, warnings = %#v", body["reasoning_effort"], warnings)
			}
		})
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should pass transformRequestBody that converts thinking options
func TestTSPortProviderTransformThinking(t *testing.T) {
	body, _ := twPrepare(t, "test-model", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{
		"thinking": map[string]interface{}{"type": "enabled", "budgetTokens": 2048}, "reasoningHistory": "interleaved",
	})})
	if twJSON(body["thinking"]) != `{"budget_tokens":2048,"type":"enabled"}` || body["reasoning_history"] != "interleaved" || body["model"] != "test-model" {
		t.Fatalf("body = %#v", body)
	}
	if twHasKey(body, "reasoningHistory") {
		t.Fatal("reasoningHistory left in the body")
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should handle thinking without budgetTokens
func TestTSPortProviderThinkingWithoutBudget(t *testing.T) {
	body, _ := twPrepare(t, "test-model", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{"thinking": map[string]interface{}{"type": "enabled"}})})
	if twJSON(body["thinking"]) != `{"type":"enabled"}` {
		t.Fatalf("thinking = %#v", body["thinking"])
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should pass through provider reasoning_effort values unchanged
func TestTSPortProviderReasoningEffortUnchanged(t *testing.T) {
	body, warnings := twPrepare(t, "test-model", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{"reasoningEffort": "max"})})
	if body["reasoning_effort"] != "max" || len(warnings) != 0 {
		t.Fatalf("body = %#v, warnings = %#v", body, warnings)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should pass through supported reasoning_effort values unchanged
func TestTSPortProviderSupportedReasoningEffortUnchanged(t *testing.T) {
	body, warnings := twPrepare(t, "test-model", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{"reasoningEffort": "medium"})})
	if body["reasoning_effort"] != "medium" || len(warnings) != 0 {
		t.Fatalf("body = %#v, warnings = %#v", body, warnings)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should map promptCacheKey to prompt_cache_key
func TestTSPortProviderPromptCacheKey(t *testing.T) {
	body, _ := twPrepare(t, "test-model", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{"promptCacheKey": "session-123"})})
	if body["prompt_cache_key"] != "session-123" || twHasKey(body, "promptCacheKey") {
		t.Fatalf("body = %#v", body)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should prefer promptCacheKey over raw prompt_cache_key
func TestTSPortProviderPromptCacheKeyPreferred(t *testing.T) {
	body, _ := twPrepare(t, "test-model", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{"prompt_cache_key": "raw-session", "promptCacheKey": "typed-session"})})
	if body["prompt_cache_key"] != "typed-session" {
		t.Fatalf("prompt_cache_key = %v", body["prompt_cache_key"])
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should map serviceTier to service_tier
func TestTSPortProviderServiceTier(t *testing.T) {
	body, _ := twPrepare(t, "test-model", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{"serviceTier": "priority"})})
	if body["service_tier"] != "priority" || twHasKey(body, "serviceTier") {
		t.Fatalf("body = %#v", body)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should prefer serviceTier over raw service_tier
func TestTSPortProviderServiceTierPreferred(t *testing.T) {
	body, _ := twPrepare(t, "test-model", &provider.GenerateOptions{ProviderOptions: twFW(map[string]interface{}{"service_tier": "standard", "serviceTier": "priority"})})
	if body["service_tier"] != "priority" {
		t.Fatalf("service_tier = %v", body["service_tier"])
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should handle request without thinking options
func TestTSPortProviderRequestWithoutThinking(t *testing.T) {
	body, _ := twPrepare(t, "test-model", &provider.GenerateOptions{})
	for _, k := range []string{"thinking", "reasoning_history", "reasoning_effort", "prompt_cache_key", "service_tier"} {
		if twHasKey(body, k) {
			t.Errorf("body has %s: %#v", k, body)
		}
	}
	if body["model"] != "test-model" {
		t.Fatalf("model = %v", body["model"])
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should set includeUsage so streaming responses report token usage
func TestTSPortProviderChatIncludeUsage(t *testing.T) {
	rec := &twRecorder{}
	m, err := New(Config{APIKey: "k", HTTPClient: twClient(rec, "text/event-stream", "data: [DONE]\n\n")}).LanguageModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	opts, _ := rec.body["stream_options"].(map[string]interface{})
	if opts["include_usage"] != true {
		t.Fatalf("stream_options = %v", rec.body["stream_options"])
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should set supportsStructuredOutputs so response_format json_schema is forwarded
func TestTSPortProviderStructuredOutputsForwarded(t *testing.T) {
	body, _ := twPrepare(t, "test-model", &provider.GenerateOptions{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: json.RawMessage(`{"type":"object"}`)}})
	rf, _ := body["response_format"].(map[string]interface{})
	if rf["type"] != "json_schema" {
		t.Fatalf("response_format = %#v", body["response_format"])
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > createFireworks > should create a FireworksProvider instance with default options
func TestTSPortProviderDefaultOptions(t *testing.T) {
	t.Setenv("FIREWORKS_API_KEY", "env-key")
	rec := &twRecorder{}
	m, _ := New(Config{HTTPClient: twClient(rec, "application/json", twChatOK)}).LanguageModel("model-id")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if rec.header.Get("Authorization") != "Bearer env-key" || rec.url != "https://api.fireworks.ai/inference/v1/chat/completions" {
		t.Fatalf("url = %q, Authorization = %q", rec.url, rec.header.Get("Authorization"))
	}
	if err := os.Unsetenv("FIREWORKS_API_KEY"); err != nil { // t.Setenv restores the value at cleanup
		t.Fatal(err)
	}
	if _, err := New(Config{HTTPClient: twClient(rec, "application/json", twChatOK)}).LanguageModel("x"); err != nil {
		t.Fatalf("model creation must not read the key: %v", err)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > createFireworks > should create a FireworksProvider instance with custom options
func TestTSPortProviderCustomOptions(t *testing.T) {
	rec := &twRecorder{}
	m, _ := New(Config{APIKey: "custom-key", BaseURL: "https://custom.url", Headers: map[string]string{"Custom-Header": "value"}, HTTPClient: twClient(rec, "application/json", twChatOK)}).LanguageModel("model-id")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if rec.header.Get("Authorization") != "Bearer custom-key" || rec.header.Get("Custom-Header") != "value" || !strings.HasPrefix(rec.url, "https://custom.url/") {
		t.Fatalf("url = %q, headers = %v", rec.url, rec.header)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > createFireworks > should return a chat model when called as a function
func TestTSPortProviderCalledAsFunction(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("foo-model-id")
	if err != nil || m.Provider() != "fireworks.chat" || m.ModelID() != "foo-model-id" {
		t.Fatalf("model = %v, err = %v", m, err)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > should construct a chat model with correct configuration
func TestTSPortProviderChatModelConfig(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("fireworks-chat-model")
	if err != nil || m.Provider() != "fireworks.chat" || m.ModelID() != "fireworks-chat-model" {
		t.Fatalf("model = %v, err = %v", m, err)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > completionModel > should construct a completion model with correct configuration
func TestTSPortProviderCompletionModelConfig(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).CompletionModel("fireworks-completion-model")
	if err != nil || m.Provider() != "fireworks.completion" || m.ModelID() != "fireworks-completion-model" {
		t.Fatalf("model = %v, err = %v", m, err)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > completionModel > should set includeUsage so streaming responses report token usage
func TestTSPortProviderCompletionIncludeUsage(t *testing.T) {
	rec := &twRecorder{}
	m, err := New(Config{APIKey: "k", HTTPClient: twClient(rec, "text/event-stream", "data: [DONE]\n\n")}).CompletionModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	opts, _ := rec.body["stream_options"].(map[string]interface{})
	if opts["include_usage"] != true || !strings.HasSuffix(rec.url, "/completions") {
		t.Fatalf("url = %q, stream_options = %v", rec.url, rec.body["stream_options"])
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > embeddingModel > should construct a text embedding model with correct configuration
func TestTSPortProviderEmbeddingModelConfig(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).EmbeddingModel("fireworks-embedding-model")
	if err != nil || m.Provider() != "fireworks.embedding" || m.ModelID() != "fireworks-embedding-model" {
		t.Fatalf("model = %v, err = %v", m, err)
	}
}

func twImageURL(t *testing.T, cfg Config) (provider.ImageModel, *twRecorder) {
	t.Helper()
	rec := &twRecorder{}
	cfg.APIKey, cfg.HTTPClient = "k", twClient(rec, "image/png", "PNG")
	m, err := New(cfg).ImageModel("accounts/fireworks/models/flux-1-dev-fp8")
	if err != nil {
		t.Fatal(err)
	}
	return m, rec
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > image > should construct an image model with correct configuration
func TestTSPortProviderImageModelConfig(t *testing.T) {
	m, rec := twImageURL(t, Config{})
	if m.Provider() != "fireworks.image" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	if _, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rec.url, "https://api.fireworks.ai/inference/v1/") {
		t.Fatalf("url = %q", rec.url)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > image > should use default settings when none provided
func TestTSPortProviderImageModelDefaults(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).ImageModel("accounts/fireworks/models/flux-1-dev-fp8")
	if err != nil || m.ModelID() != "accounts/fireworks/models/flux-1-dev-fp8" || m.Provider() != "fireworks.image" {
		t.Fatalf("model = %v, err = %v", m, err)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > image > should respect custom baseURL
func TestTSPortProviderImageCustomBaseURL(t *testing.T) {
	m, rec := twImageURL(t, Config{BaseURL: "https://custom.api.fireworks.ai"})
	if _, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rec.url, "https://custom.api.fireworks.ai/") {
		t.Fatalf("url = %q", rec.url)
	}
}
