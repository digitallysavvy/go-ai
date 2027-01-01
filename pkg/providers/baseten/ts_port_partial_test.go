package baseten

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tpcCall runs doGenerate or doStream like TS callModel and returns the request
// body, the path and the stream-start/result warnings.
type tpcCall struct {
	id        string
	dedicated bool
	format    *provider.ResponseFormat
	reasoning *types.ReasoningLevel
	provOpts  map[string]interface{}
}

func tpcRun(t *testing.T, method string, c tpcCall) (map[string]interface{}, []types.Warning) {
	t.Helper()
	srv, cap := r88provcServer(t)
	cfg := Config{APIKey: "test-api-key", BaseURL: srv.URL + "/v1"}
	if c.dedicated {
		cfg.ModelURL = srv.URL + "/sync/v1"
	}
	id := c.id
	if id == "" {
		id = r88provcDeepSeek
	}
	model, err := New(cfg).LanguageModel(id)
	if err != nil {
		t.Fatal(err)
	}
	format := c.format
	if format == nil {
		format = &provider.ResponseFormat{Type: "json", Schema: []byte(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`)}
	}
	opts := &provider.GenerateOptions{
		Prompt:          types.Prompt{System: "You are a helpful assistant.", Text: "Reply with PONG."},
		ResponseFormat:  format,
		Reasoning:       c.reasoning,
		ProviderOptions: c.provOpts,
	}
	var warnings []types.Warning
	if method == "generate" {
		res, err := model.DoGenerate(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		warnings = res.Warnings
	} else {
		stream, err := model.DoStream(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		for {
			chunk, err := stream.Next()
			if err != nil {
				break
			}
			if chunk.Type == provider.ChunkTypeStreamStart {
				warnings = chunk.Warnings
			}
		}
		_ = stream.Close()
	}
	cap.mu.Lock()
	defer cap.mu.Unlock()
	return cap.body, warnings
}

func tpcMsg(t *testing.T, body map[string]interface{}, i int) map[string]interface{} {
	t.Helper()
	msgs, _ := body["messages"].([]interface{})
	if i >= len(msgs) {
		t.Fatalf("messages = %#v", msgs)
	}
	return msgs[i].(map[string]interface{})
}

func tpcEq(a, b map[string]interface{}) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range b {
		if a[k] != v {
			return false
		}
	}
	return true
}

// TS: packages/baseten/src/baseten-chat-language-model.test.ts :: %s > should use the schema in the prompt without JSON mode when reasoning is enabled
func TestTSPortChatSchemaInPromptWhenReasoning(t *testing.T) {
	high := types.ReasoningHigh
	schema := `{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			body, warnings := tpcRun(t, method, tpcCall{reasoning: &high})
			if _, ok := body["response_format"]; ok {
				t.Fatalf("response_format sent: %v", body["response_format"])
			}
			if body["reasoning_effort"] != "high" {
				t.Fatalf("reasoning_effort = %v", body["reasoning_effort"])
			}
			first := tpcMsg(t, body, 0)
			if c, _ := first["content"].(string); len(first) != 2 || first["role"] != "system" || !strings.Contains(c, schema) {
				t.Fatalf("first message = %#v", first)
			}
			msgs := body["messages"].([]interface{})
			if len(msgs) != 3 ||
				!tpcEq(tpcMsg(t, body, 1), map[string]interface{}{"role": "system", "content": "You are a helpful assistant."}) ||
				!tpcEq(tpcMsg(t, body, 2), map[string]interface{}{"role": "user", "content": "Reply with PONG."}) {
				t.Fatalf("messages = %#v", msgs)
			}
			found := false
			for _, w := range warnings {
				if w.Type == "compatibility" && w.Feature == "responseFormat" && strings.Contains(w.Details, "injected into the system message") {
					found = true
				}
			}
			if !found {
				t.Fatalf("warnings = %#v", warnings)
			}
		})
	}
}

// TS: packages/baseten/src/baseten-chat-language-model.test.ts :: %s > should omit JSON mode without a schema when reasoning uses its default
func TestTSPortChatJSONWithoutSchemaDefaultReasoning(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			body, _ := tpcRun(t, method, tpcCall{format: &provider.ResponseFormat{Type: "json"}})
			if _, ok := body["response_format"]; ok {
				t.Fatal("response_format sent")
			}
			if _, ok := body["reasoning_effort"]; ok {
				t.Fatal("reasoning_effort sent")
			}
			if first := tpcMsg(t, body, 0); !tpcEq(first, map[string]interface{}{"role": "system", "content": "You MUST answer with JSON."}) {
				t.Fatalf("first = %#v", first)
			}
		})
	}
}

// TS: packages/baseten/src/baseten-chat-language-model.test.ts :: %s > should retain JSON Schema when reasoning is disabled with %j
func TestTSPortChatRetainsSchemaWhenReasoningDisabled(t *testing.T) {
	none := types.ReasoningNone
	for name, c := range map[string]tpcCall{
		"reasoning none":                     {reasoning: &none},
		"provider reasoningEffort none":      {provOpts: map[string]interface{}{"baseten": map[string]interface{}{"reasoningEffort": "none"}}},
		"raw provider reasoning_effort none": {provOpts: map[string]interface{}{"baseten": map[string]interface{}{"reasoning_effort": "none"}}},
	} {
		for _, method := range []string{"generate", "stream"} {
			t.Run(name+"/"+method, func(t *testing.T) {
				body, warnings := tpcRun(t, method, c)
				rf, _ := body["response_format"].(map[string]interface{})
				if rf["type"] != "json_schema" || body["reasoning_effort"] != "none" || len(body["messages"].([]interface{})) != 2 || len(warnings) != 0 {
					t.Fatalf("body = %#v, warnings = %#v", body, warnings)
				}
			})
		}
	}
}

// TS: packages/baseten/src/baseten-chat-language-model.test.ts :: %s > should leave text requests unchanged
func TestTSPortChatTextRequestsUnchanged(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			high := types.ReasoningHigh
			body, warnings := tpcRun(t, method, tpcCall{format: &provider.ResponseFormat{Type: "text"}, reasoning: &high})
			if _, ok := body["response_format"]; ok || len(body["messages"].([]interface{})) != 2 || len(warnings) != 0 {
				t.Fatalf("body = %#v, warnings = %#v", body, warnings)
			}
		})
	}
}

// TS: packages/baseten/src/baseten-chat-language-model.test.ts :: %s > should retain JSON Schema for other models
func TestTSPortChatRetainsSchemaOtherModels(t *testing.T) {
	high := types.ReasoningHigh
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			body, warnings := tpcRun(t, method, tpcCall{id: "zai-org/GLM-4.7", reasoning: &high})
			rf, _ := body["response_format"].(map[string]interface{})
			if rf["type"] != "json_schema" || len(body["messages"].([]interface{})) != 2 || len(warnings) != 0 {
				t.Fatalf("body = %#v, warnings = %#v", body, warnings)
			}
		})
	}
}

// TS: packages/baseten/src/baseten-chat-language-model.test.ts :: %s > should leave dedicated deployments unchanged
func TestTSPortChatDedicatedDeploymentUnchanged(t *testing.T) {
	high := types.ReasoningHigh
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			body, warnings := tpcRun(t, method, tpcCall{dedicated: true, reasoning: &high})
			rf, _ := body["response_format"].(map[string]interface{})
			if rf["type"] != "json_schema" || len(body["messages"].([]interface{})) != 2 || len(warnings) != 0 {
				t.Fatalf("body = %#v, warnings = %#v", body, warnings)
			}
		})
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > supportsStructuredOutputs > should be set for a dedicated /sync/v1 deployment
func TestTSPortSupportsStructuredOutputsDedicated(t *testing.T) {
	// Observable as response_format json_schema (not json_object) on the wire.
	body, _ := tpcRun(t, "generate", tpcCall{id: "m", dedicated: true})
	rf, _ := body["response_format"].(map[string]interface{})
	if rf["type"] != "json_schema" {
		t.Fatalf("response_format = %#v", body["response_format"])
	}
	if _, ok := rf["json_schema"].(map[string]interface{})["schema"]; !ok {
		t.Fatalf("schema dropped: %#v", rf)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > errorStructure > should ignore unknown keys alongside the error
func TestTSPortErrorStructureIgnoresUnknownKeys(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"Model not found"},"request_id":"chatcmpl-abc123"}`))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "k", ModelURL: srv.URL + "/sync/v1"}).LanguageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) || pe.Message != "Model not found" {
		t.Fatalf("err = %#v", err)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > should handle /sync/v1 endpoints correctly
func TestTSPortChatSyncV1Endpoint(t *testing.T) {
	seen, err := tpGenerate(t, Config{ModelURL: "https://model-123.api.baseten.co/environments/production/sync/v1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if seen.url != "https://model-123.api.baseten.co/environments/production/sync/v1/chat/completions" || seen.body["model"] != "placeholder" {
		t.Fatalf("url = %q model = %v", seen.url, seen.body["model"])
	}
	m, err := New(Config{APIKey: "k", ModelURL: "https://model-123.api.baseten.co/environments/production/sync/v1"}).ChatModel("")
	if err != nil || m.Provider() != "baseten.chat" {
		t.Fatalf("model = %v, err = %v", m, err)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > createBaseten > should create a BasetenProvider instance with default options
func TestTSPortCreateDefaultOptions(t *testing.T) {
	t.Setenv("BASETEN_API_KEY", "mock-api-key")
	seen := &tpSeen{}
	p := New(Config{HTTPClient: tpClient(seen, 200, "application/json", tpChatOK)})
	m, err := p.ChatModel("deepseek-ai/DeepSeek-V3-0324")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "baseten.chat" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if got := seen.header.Get("Authorization"); got != "Bearer mock-api-key" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > Headers > should include Authorization header with API key
func TestTSPortAuthorizationHeader(t *testing.T) {
	seen, err := tpGenerate(t, Config{APIKey: "mock-api-key"}, "test-model")
	if err != nil {
		t.Fatal(err)
	}
	if got := seen.header.Get("Authorization"); got != "Bearer mock-api-key" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > textEmbeddingModel > should throw error when no modelURL is provided
func TestTSPortEmbeddingNoModelURL(t *testing.T) {
	_, err := New(Config{APIKey: "k"}).EmbeddingModel("")
	if want := "No model URL provided for embeddings. Please set modelURL option for embeddings."; err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > Error handling > should handle missing modelURL for embeddings gracefully
func TestTSPortEmbeddingMissingModelURLGraceful(t *testing.T) {
	_, err := New(Config{APIKey: "k"}).EmbeddingModel("")
	if want := "No model URL provided for embeddings. Please set modelURL option for embeddings."; err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > textEmbeddingModel > should throw error for /predict endpoints (not supported with Performance Client)
func TestTSPortEmbeddingPredictRejected(t *testing.T) {
	_, err := New(Config{APIKey: "k", ModelURL: "https://model-123.api.baseten.co/environments/production/predict"}).EmbeddingModel("")
	if want := "Not supported. You must use a /sync or /sync/v1 endpoint for embeddings."; err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > textEmbeddingModel > should construct embedding model for /sync endpoints
func TestTSPortEmbeddingSyncEndpoint(t *testing.T) {
	seen := &tpSeen{}
	p := New(Config{APIKey: "k", ModelURL: "https://model-123.api.baseten.co/environments/production/sync", HTTPClient: tpClient(seen, 200, "application/json", `{"data":[{"embedding":[0.1],"index":0}],"usage":{"prompt_tokens":1,"total_tokens":1}}`)})
	m, err := p.EmbeddingModel("")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "baseten.embedding" || m.ModelID() != "embeddings" {
		t.Fatalf("provider = %q model = %q", m.Provider(), m.ModelID())
	}
	if _, err := m.DoEmbed(context.Background(), "a", nil); err != nil {
		t.Fatal(err)
	}
	if seen.url != "https://model-123.api.baseten.co/environments/production/sync/v1/embeddings" {
		t.Fatalf("url = %q", seen.url)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > Error handling > should handle unsupported image models
func TestTSPortUnsupportedImageModels(t *testing.T) {
	var nsm *providererrors.NoSuchModelError
	if m, err := New(Config{APIKey: "k"}).ImageModel("unsupported-model"); m != nil || !errors.As(err, &nsm) {
		t.Fatalf("ImageModel = %v, %v", m, err)
	}
}

// TS: packages/baseten/src/baseten-embedding-model.test.ts :: doEmbed > batch limit > should reject more than 128 values
func TestTSPortEmbeddingRejectsMoreThan128(t *testing.T) {
	seen := &tpSeen{}
	m, err := New(Config{APIKey: "test-api-key", ModelURL: "https://model-123.api.baseten.co/sync", HTTPClient: tpClient(seen, 200, "application/json", `{}`)}).EmbeddingModel("")
	if err != nil {
		t.Fatal(err)
	}
	values := make([]string, 129)
	for i := range values {
		values[i] = "value"
	}
	_, err = m.DoEmbedMany(context.Background(), values, nil)
	var tooMany *providererrors.TooManyEmbeddingValuesForCallError
	if !errors.As(err, &tooMany) || tooMany.MaxEmbeddingsPerCall != 128 || len(tooMany.Values) != 129 {
		t.Fatalf("err = %#v", err)
	}
	if seen.url != "" {
		t.Fatalf("a request was sent to %q", seen.url)
	}
}
