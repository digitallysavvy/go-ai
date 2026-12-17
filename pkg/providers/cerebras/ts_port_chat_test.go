package cerebras

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tcpFixtureOpts(format string) *provider.GenerateOptions {
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}}
	if format != "" {
		opts.ResponseFormat = &provider.ResponseFormat{Type: format}
	}
	return opts
}

func tcpGenerate(t *testing.T, fixture, format string) *types.GenerateResult {
	t.Helper()
	m := cerebrasFixtureModel(t, "application/json", readCerebrasFixture(t, fixture))
	res, err := m.DoGenerate(context.Background(), tcpFixtureOpts(format))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func tcpReasoning(t *testing.T, res *types.GenerateResult) string {
	t.Helper()
	for _, p := range res.Content {
		if r, ok := p.(types.ReasoningContent); ok {
			return r.Text
		}
	}
	t.Fatalf("no reasoning part in %v", cerebrasContentKinds(res.Content))
	return ""
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: doGenerate > maps Cerebras provider options to request fields
func TestTSPortCerebrasMapsProviderOptions(t *testing.T) {
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	m := r88toolsModel(t, srv, nil)
	_, err := m.DoGenerate(context.Background(), r88toolsOpts(map[string]any{
		"user": "user-123", "strictJsonSchema": false, "parallelToolCalls": false, "logprobs": true, "topLogprobs": 2,
		"logitBias": map[string]any{"42": 1}, "serviceTier": "priority", "reasoningEffort": "none", "reasoningFormat": "parsed",
		"prediction": map[string]any{"type": "content", "content": "expected"}, "promptCacheKey": "cache-key",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"user": "user-123", "parallel_tool_calls": false, "logprobs": true, "top_logprobs": float64(2),
		"logit_bias": map[string]any{"42": float64(1)}, "service_tier": "priority", "reasoning_effort": "none",
		"reasoning_format": "parsed", "prediction": map[string]any{"type": "content", "content": "expected"}, "prompt_cache_key": "cache-key",
	}
	body := rec.bodies[0]
	for k, v := range want {
		if !reflect.DeepEqual(body[k], v) {
			t.Errorf("%s = %#v, want %#v", k, body[k], v)
		}
	}
	for _, k := range []string{"parallelToolCalls", "reasoningFormat", "promptCacheKey"} {
		if _, ok := body[k]; ok {
			t.Errorf("body leaks %q", k)
		}
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: doGenerate > finish reason normalization > drops the captured repeated tool call when structured output text is present
func TestTSPortCerebrasDropsRepeatedToolCallWithStructuredText(t *testing.T) {
	res := tcpGenerate(t, "cerebras-structured-output-tools.2.json", "json")
	if got := tcpReasoning(t, res); !strings.HasPrefix(got, "The function returned 2026 as the magic number.") {
		t.Errorf("reasoning = %q", got)
	}
	if res.Text != `{"result":"2026"}` || len(res.ToolCalls) != 0 {
		t.Errorf("text %q, tool calls %+v", res.Text, res.ToolCalls)
	}
	if res.FinishReason != types.FinishReasonStop || res.RawFinishReason != "tool_calls" {
		t.Errorf("finish = %s/%s", res.FinishReason, res.RawFinishReason)
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: doGenerate > finish reason normalization > preserves the captured mixed response without structured output
func TestTSPortCerebrasPreservesMixedResponseWithoutStructuredOutput(t *testing.T) {
	res := tcpGenerate(t, "cerebras-structured-output-tools.2.json", "")
	if res.Text != `{"result":"2026"}` || len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "0babb4517" ||
		res.ToolCalls[0].ToolName != "nonUsefulTool" || res.ToolCalls[0].RawArguments != "{}" {
		t.Errorf("text %q, tool calls %+v", res.Text, res.ToolCalls)
	}
	if res.FinishReason != types.FinishReasonToolCalls || res.RawFinishReason != "tool_calls" {
		t.Errorf("finish = %s/%s", res.FinishReason, res.RawFinishReason)
	}
}

func tcpStream(t *testing.T) []*provider.StreamChunk {
	t.Helper()
	var sse strings.Builder
	for _, line := range strings.Split(readCerebrasFixture(t, "cererebras-structured-output-tools.1.chunks.txt"), "\n") {
		if strings.TrimSpace(line) != "" {
			sse.WriteString("data: " + line + "\n\n")
		}
	}
	sse.WriteString("data: [DONE]\n\n")
	m := cerebrasFixtureModel(t, "text/event-stream", sse.String())
	stream, err := m.DoStream(context.Background(), tcpFixtureOpts("json"))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close() //nolint:errcheck
	var chunks []*provider.StreamChunk
	for {
		c, err := stream.Next()
		if err != nil {
			break
		}
		chunks = append(chunks, c)
	}
	return chunks
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: doStream > finish reason normalization > normalizes captured streamed structured output with tool calls finish reason
func TestTSPortCerebrasStreamNormalizesFinishReason(t *testing.T) {
	chunks := tcpStream(t)
	last := chunks[len(chunks)-1]
	if last.Type != provider.ChunkTypeFinish || last.FinishReason != types.FinishReasonStop || last.RawFinishReason != "tool_calls" {
		t.Fatalf("last = %+v", last)
	}
	u := last.Usage
	if u == nil || *u.InputTokens != 433 || *u.OutputTokens != 122 {
		t.Fatalf("usage = %+v", u)
	}
	var meta map[string]any
	if err := json.Unmarshal(last.ProviderMetadata, &meta); err != nil {
		t.Fatal(err)
	}
	c, _ := meta["cerebras"].(map[string]any)
	if c["acceptedPredictionTokens"] != float64(0) || c["rejectedPredictionTokens"] != float64(0) {
		t.Fatalf("providerMetadata = %v", meta)
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: doStream > finish reason normalization > drops the spurious tool calls from a mixed structured-output stream
func TestTSPortCerebrasStreamDropsSpuriousToolCalls(t *testing.T) {
	for _, c := range tcpStream(t) {
		if c.Type == provider.ChunkTypeToolCall {
			t.Fatalf("tool-call chunk %+v", c)
		}
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > doGenerate > sends service_tier in the body and the queue_threshold header
func TestTSPortCerebrasSendsServiceTierAndQueueThreshold(t *testing.T) {
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	_, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(map[string]any{"serviceTier": "flex", "queueThreshold": 200}))
	if err != nil {
		t.Fatal(err)
	}
	body := rec.bodies[0]
	if body["service_tier"] != "flex" || body["serviceTier"] != nil || body["queueThreshold"] != nil {
		t.Fatalf("body = %v", body)
	}
	if got := rec.headers[0].Get("queue_threshold"); got != "200" {
		t.Fatalf("queue_threshold = %q", got)
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > doGenerate > omits the queue_threshold header when queueThreshold is not set
func TestTSPortCerebrasOmitsQueueThresholdHeader(t *testing.T) {
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	if _, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(map[string]any{"serviceTier": "auto"})); err != nil {
		t.Fatal(err)
	}
	if vals := rec.headers[0].Values("queue_threshold"); len(vals) != 0 {
		t.Fatalf("queue_threshold = %v", vals)
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > doGenerate > gives queueThreshold precedence over header casing without mutating callers
func TestTSPortCerebrasQueueThresholdPrecedence(t *testing.T) {
	TestR88toolsCerebrasQueueThresholdHeaderPrecedence(t)
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > doGenerate > exposes the effective service tier from service_tier
func TestTSPortCerebrasExposesServiceTier(t *testing.T) {
	srv, _ := r88toolsServer(t, r88toolsJSON(`,"service_tier":"flex"`))
	res, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(map[string]any{"serviceTier": "auto"}))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := res.ProviderMetadata["cerebras"].(map[string]interface{})
	if c["serviceTier"] != "flex" {
		t.Fatalf("providerMetadata = %v", res.ProviderMetadata)
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > doGenerate > does not fabricate missing serviceTier metadata (%s)
func TestTSPortCerebrasNoFabricatedServiceTier(t *testing.T) {
	for _, extra := range []string{``, `,"service_tier":null`} {
		srv, _ := r88toolsServer(t, r88toolsJSON(extra))
		res, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(map[string]any{"serviceTier": "auto"}))
		if err != nil {
			t.Fatal(err)
		}
		c, _ := res.ProviderMetadata["cerebras"].(map[string]interface{})
		if _, has := c["serviceTier"]; has {
			t.Fatalf("%q: providerMetadata = %v", extra, res.ProviderMetadata)
		}
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > doStream > does not fabricate missing streamed tier metadata (%s)
func TestTSPortCerebrasNoFabricatedStreamTier(t *testing.T) {
	first := `{"id":"chatcmpl-test","model":"gpt-oss-120b","choices":[{"delta":{"role":"assistant","content":"blue"}}]%s}`
	last := `{"id":"chatcmpl-test","model":"gpt-oss-120b","choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}%s}`
	for _, tier := range []string{``, `,"service_tier":null`} {
		srv, _ := r88toolsServer(t, r88toolsSSE(strings.Replace(first, "%s", tier, 1), strings.Replace(last, "%s", tier, 1)))
		stream, err := r88toolsModel(t, srv, nil).DoStream(context.Background(), r88toolsOpts(map[string]any{"serviceTier": "auto"}))
		if err != nil {
			t.Fatal(err)
		}
		c, _ := r88toolsFinishMetadata(t, stream)["cerebras"].(map[string]any)
		if _, has := c["serviceTier"]; has {
			t.Fatalf("%q: fabricated tier %v", tier, c)
		}
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > doStream > uses the final returned tier while preserving prediction metadata
func TestTSPortCerebrasStreamFinalTierKeepsPrediction(t *testing.T) {
	usage := `{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2,"completion_tokens_details":{"accepted_prediction_tokens":1,"rejected_prediction_tokens":0}}`
	srv, _ := r88toolsServer(t, r88toolsSSE(
		`{"id":"chatcmpl-test","model":"gpt-oss-120b","choices":[{"delta":{"role":"assistant","content":"blue"}}],"service_tier":"auto"}`,
		`{"id":"chatcmpl-test","model":"gpt-oss-120b","choices":[{"delta":{},"finish_reason":"stop"}],"usage":`+usage+`,"service_tier":"flex"}`))
	stream, err := r88toolsModel(t, srv, nil).DoStream(context.Background(), r88toolsOpts(nil))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := r88toolsFinishMetadata(t, stream)["cerebras"].(map[string]any)
	if c["serviceTier"] != "flex" || c["acceptedPredictionTokens"] != float64(1) || c["rejectedPredictionTokens"] != float64(0) {
		t.Fatalf("cerebras metadata = %v", c)
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > doStream > sends the queue_threshold header and exposes the effective tier
func TestTSPortCerebrasStreamQueueThresholdAndTier(t *testing.T) {
	srv, rec := r88toolsServer(t, r88toolsSSE(
		`{"id":"chatcmpl-test","model":"gpt-oss-120b","choices":[{"delta":{"role":"assistant","content":"blue"}}]}`,
		`{"id":"chatcmpl-test","model":"gpt-oss-120b","choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2},"service_tier":"flex"}`))
	stream, err := r88toolsModel(t, srv, nil).DoStream(context.Background(), r88toolsOpts(map[string]any{"serviceTier": "flex", "queueThreshold": 150}))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := r88toolsFinishMetadata(t, stream)["cerebras"].(map[string]any)
	if rec.headers[0].Get("queue_threshold") != "150" || c["serviceTier"] != "flex" {
		t.Fatalf("header %q, metadata %v", rec.headers[0].Get("queue_threshold"), c)
	}
}

func tcpRejects(t *testing.T, stream bool, v any) {
	t.Helper()
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	m := r88toolsModel(t, srv, nil)
	var err error
	if stream {
		_, err = m.DoStream(context.Background(), r88toolsOpts(map[string]any{"queueThreshold": v}))
	} else {
		_, err = m.DoGenerate(context.Background(), r88toolsOpts(map[string]any{"queueThreshold": v}))
	}
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("%v: err = %v, want InvalidArgumentError", v, err)
	}
	if len(rec.bodies) != 0 {
		t.Fatalf("%v: %d requests reached the server", v, len(rec.bodies))
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > option validation > rejects a queueThreshold below the valid range
func TestTSPortCerebrasRejectsQueueThresholdBelowRange(t *testing.T) { tcpRejects(t, false, 5) }

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > option validation > rejects a queueThreshold above the valid range
func TestTSPortCerebrasRejectsQueueThresholdAboveRange(t *testing.T) { tcpRejects(t, false, 25000) }

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > option validation > rejects a non-integer queueThreshold
func TestTSPortCerebrasRejectsNonIntegerQueueThreshold(t *testing.T) { tcpRejects(t, false, 100.5) }

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > option validation > rejects invalid options on the streaming path too
func TestTSPortCerebrasRejectsInvalidOptionsWhenStreaming(t *testing.T) { tcpRejects(t, true, 5) }

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > option validation > accepts the inclusive queueThreshold boundaries
func TestTSPortCerebrasAcceptsQueueThresholdBoundaries(t *testing.T) {
	for _, v := range []int{50, 20000} {
		srv, rec := r88toolsServer(t, r88toolsJSON(""))
		if _, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(map[string]any{"queueThreshold": v})); err != nil {
			t.Fatalf("%d: %v", v, err)
		}
		if len(rec.bodies) != 1 {
			t.Fatalf("%d: %d requests", v, len(rec.bodies))
		}
	}
}

// TS: packages/cerebras/src/cerebras-chat-language-model.test.ts :: service tiers > option validation > preserves the existing runtime option pass-through
func TestTSPortCerebrasRuntimeOptionPassThrough(t *testing.T) {
	long := strings.Repeat("x", 1025)
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	_, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(map[string]any{
		"queueThreshold": 200, "serviceTier": "future-tier", "reasoningEffort": nil, "topLogprobs": 21, "promptCacheKey": long,
	}))
	if err != nil {
		t.Fatal(err)
	}
	body := rec.bodies[0]
	if body["service_tier"] != "future-tier" || body["top_logprobs"] != float64(21) || body["prompt_cache_key"] != long {
		t.Fatalf("body = %v", body)
	}
	if v, ok := body["reasoning_effort"]; !ok || v != nil {
		t.Fatalf("reasoning_effort = %v (present %v)", v, ok)
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > createCerebras > should convert assistant reasoning_content to reasoning
func TestTSPortCerebrasConvertsReasoningContent(t *testing.T) {
	body := map[string]interface{}{
		"model": "model-id",
		"messages": []interface{}{
			map[string]interface{}{"role": "user", "content": "what is the magic number?"},
			map[string]interface{}{"role": "assistant", "content": nil, "reasoning_content": "I should call a tool.",
				"tool_calls": []interface{}{map[string]interface{}{"id": "tool-call-id", "type": "function", "function": map[string]interface{}{"name": "getNumber", "arguments": "{}"}}}},
			map[string]interface{}{"role": "tool", "tool_call_id": "tool-call-id", "content": "2026"},
		},
	}
	got := transformCerebrasRequestBody(body)
	want := map[string]interface{}{
		"model": "model-id",
		"messages": []interface{}{
			map[string]interface{}{"role": "user", "content": "what is the magic number?"},
			map[string]interface{}{"role": "assistant", "content": nil, "reasoning": "I should call a tool.",
				"tool_calls": []interface{}{map[string]interface{}{"id": "tool-call-id", "type": "function", "function": map[string]interface{}{"name": "getNumber", "arguments": "{}"}}}},
			map[string]interface{}{"role": "tool", "tool_call_id": "tool-call-id", "content": "2026"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > service tier options > maps serviceTier to service_tier in the request body
func TestTSPortCerebrasMapsServiceTierToBody(t *testing.T) {
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	if _, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(map[string]any{"serviceTier": "flex"})); err != nil {
		t.Fatal(err)
	}
	if rec.bodies[0]["service_tier"] != "flex" {
		t.Fatalf("body = %v", rec.bodies[0])
	}
	if _, ok := rec.bodies[0]["serviceTier"]; ok {
		t.Fatalf("body keeps serviceTier: %v", rec.bodies[0])
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > service tier options > strips queueThreshold from the request body
func TestTSPortCerebrasStripsQueueThresholdFromBody(t *testing.T) {
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	if _, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(map[string]any{"serviceTier": "auto", "queueThreshold": 200})); err != nil {
		t.Fatal(err)
	}
	body := rec.bodies[0]
	if body["service_tier"] != "auto" {
		t.Fatalf("body = %v", body)
	}
	for _, k := range []string{"queueThreshold", "queue_threshold"} {
		if _, ok := body[k]; ok {
			t.Fatalf("body has %q: %v", k, body)
		}
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > service tier options > does not add service_tier when serviceTier is absent
func TestTSPortCerebrasNoServiceTierWhenAbsent(t *testing.T) {
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	if _, err := r88toolsModel(t, srv, nil).DoGenerate(context.Background(), r88toolsOpts(nil)); err != nil {
		t.Fatal(err)
	}
	if _, ok := rec.bodies[0]["service_tier"]; ok {
		t.Fatalf("body = %v", rec.bodies[0])
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > service tier options > wires a metadata extractor that surfaces the effective tier
func TestTSPortCerebrasMetadataExtractorSurfacesTier(t *testing.T) {
	ex := cerebrasMetadataExtractor{}
	got, _ := ex.ExtractMetadata(context.Background(), map[string]interface{}{"service_tier": "flex"})
	if !reflect.DeepEqual(got, map[string]interface{}{"cerebras": map[string]interface{}{"serviceTier": "flex"}}) {
		t.Fatalf("got %v", got)
	}
	if got, _ := ex.ExtractMetadata(context.Background(), map[string]interface{}{}); got != nil {
		t.Fatalf("empty body gave %v", got)
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > service tier options > builds streamed metadata only when the tier is returned
func TestTSPortCerebrasStreamMetadataOnlyWithTier(t *testing.T) {
	ex := cerebrasMetadataExtractor{}
	withTier := ex.CreateStreamExtractor()
	withTier.ProcessChunk(map[string]interface{}{"choices": []interface{}{map[string]interface{}{"delta": map[string]interface{}{"content": "blue"}}}})
	withTier.ProcessChunk(map[string]interface{}{"service_tier": "flex"})
	if got := withTier.BuildMetadata(); !reflect.DeepEqual(got, map[string]interface{}{"cerebras": map[string]interface{}{"serviceTier": "flex"}}) {
		t.Fatalf("got %v", got)
	}
	without := ex.CreateStreamExtractor()
	without.ProcessChunk(map[string]interface{}{"choices": []interface{}{map[string]interface{}{"delta": map[string]interface{}{"content": "blue"}}}})
	if got := without.BuildMetadata(); got != nil {
		t.Fatalf("got %v", got)
	}
}

// tcpKeyHeader sends one request and returns the Authorization and User-Agent headers.
func tcpKeyHeader(t *testing.T, cfg Config) (auth, ua, custom string) {
	t.Helper()
	srv, rec := r88toolsServer(t, r88toolsJSON(""))
	cfg.BaseURL = srv.URL
	m, err := New(cfg).LanguageModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), r88toolsOpts(nil)); err != nil {
		t.Fatal(err)
	}
	h := rec.headers[0]
	return h.Get("Authorization"), h.Get("User-Agent"), h.Get("Custom-Header")
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > createCerebras > should create a CerebrasProvider instance with default options
func TestTSPortCerebrasDefaultsToEnvironmentKey(t *testing.T) {
	t.Setenv("CEREBRAS_API_KEY", "env-key-value")
	if auth, _, _ := tcpKeyHeader(t, Config{}); auth != "Bearer env-key-value" {
		t.Fatalf("Authorization = %q", auth)
	}
	t.Setenv("CEREBRAS_API_KEY", "")
	m, err := New(Config{BaseURL: "http://127.0.0.1:1"}).LanguageModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), r88toolsOpts(nil))
	var lk *providererrors.LoadAPIKeyError
	if !errors.As(err, &lk) || !strings.Contains(err.Error(), "CEREBRAS_API_KEY") || !strings.Contains(err.Error(), "Cerebras API key") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > createCerebras > should create a CerebrasProvider instance with custom options
func TestTSPortCerebrasCustomOptions(t *testing.T) {
	t.Setenv("CEREBRAS_API_KEY", "env-key-value")
	auth, _, custom := tcpKeyHeader(t, Config{APIKey: "custom-key", Headers: map[string]string{"Custom-Header": "value"}})
	if auth != "Bearer custom-key" || custom != "value" {
		t.Fatalf("Authorization %q, Custom-Header %q", auth, custom)
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > createCerebras > should pass header
func TestTSPortCerebrasUserAgent(t *testing.T) {
	_, ua, _ := tcpKeyHeader(t, Config{APIKey: "k"})
	if !strings.Contains(ua, "ai-sdk-cerebras/") {
		t.Fatalf("User-Agent = %q", ua)
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > languageModel > should construct a language model with correct configuration
func TestTSPortCerebrasLanguageModelFactory(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("foo-model-id")
	if _, ok := m.(*LanguageModel); err != nil || !ok || m.ModelID() != "foo-model-id" || m.Provider() != "cerebras.chat" {
		t.Fatalf("model = %T %v, err = %v", m, m, err)
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > chat > should construct a chat model with correct configuration
func TestTSPortCerebrasChatModelFactory(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).ChatModel("foo-model-id")
	if _, ok := m.(*LanguageModel); err != nil || !ok || m.ModelID() != "foo-model-id" || m.Provider() != "cerebras.chat" {
		t.Fatalf("model = %T %v, err = %v", m, m, err)
	}
}

// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > embeddingModel > should throw NoSuchModelError when attempting to create embedding model
func TestTSPortCerebrasEmbeddingModelThrows(t *testing.T) {
	_, err := New(Config{APIKey: "k"}).EmbeddingModel("any-model")
	var nsm *providererrors.NoSuchModelError
	if !errors.As(err, &nsm) || !strings.Contains(err.Error(), "No such embeddingModel: any-model") {
		t.Fatalf("err = %v", err)
	}
}
