package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts.
// The TS model is createOpenAICompatible({name: 'test-provider'}) or
// new OpenAICompatibleChatLanguageModel('grok-3', {provider: 'test-provider'});
// the Go one is openai.New with OpenAICompatible and Name "test-provider"
// (r90provbCompatModel / tsCompatChatModel).

// tsCompatPrompt is TS TEST_PROMPT: one user message "Hello".
func tsCompatPrompt() types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}
}

// tsCompatServer answers every request with respond and records the decoded
// request bodies.
type tsCompatServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []map[string]interface{}
}

func newTSCompatServer(t *testing.T, contentType, respond string) *tsCompatServer {
	t.Helper()
	s := &tsCompatServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.bodies = append(s.bodies, body)
		s.mu.Unlock()
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write([]byte(respond))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *tsCompatServer) calls() []map[string]interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]interface{}(nil), s.bodies...)
}

// tsCompatChatModel is TS new OpenAICompatibleChatLanguageModel('grok-3',
// {provider: 'test-provider', ...}) with cfg's hooks.
func tsCompatChatModel(t *testing.T, baseURL string, cfg Config) *LanguageModel {
	t.Helper()
	cfg.APIKey, cfg.BaseURL, cfg.OpenAICompatible = "k", baseURL, true
	if cfg.Name == "" {
		cfg.Name, cfg.ChatProviderName = "test-provider", "test-provider"
	}
	m, err := New(cfg).ChatModel("grok-3")
	if err != nil {
		t.Fatal(err)
	}
	return m.(*LanguageModel)
}

const tsCompatTransformStream = `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1711115037,"model":"grok-3","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello"},"finish_reason":null}]}

data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1711115037,"model":"grok-3","choices":[{"index":0,"delta":{"content":"!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}

data: [DONE]

`

// tsCompatTransform records each call of a TS transformFn that adds
// custom_field (Go: TransformRequestBodyWithWarnings, which receives the
// body; TS also passes the warnings array, [] here).
type tsCompatTransform struct {
	calls []map[string]interface{}
}

func (f *tsCompatTransform) fn(body map[string]interface{}) (map[string]interface{}, []types.Warning) {
	seen := map[string]interface{}{}
	for k, v := range body {
		seen[k] = v
	}
	f.calls = append(f.calls, seen)
	out := map[string]interface{}{}
	for k, v := range body {
		out[k] = v
	}
	out["custom_field"] = "added-by-transform"
	return out, nil
}

func tsCompatWantHelloBody(t *testing.T, body map[string]interface{}) {
	t.Helper()
	want := []interface{}{map[string]interface{}{"role": "user", "content": "Hello"}}
	if body["model"] != "grok-3" || !reflect.DeepEqual(r90provbJSONValue(t, body["messages"]), want) {
		t.Fatalf("transform saw model %v messages %v, want grok-3 and the Hello message", body["model"], body["messages"])
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: transformRequestBody > should transform request body in doGenerate when transformRequestBody is provided
func TestTSPortCompatChatTransformRequestBodyDoGenerate(t *testing.T) {
	srv := newTSCompatServer(t, "application/json", r90provbTextResponse)
	tf := &tsCompatTransform{}
	m := tsCompatChatModel(t, srv.URL, Config{TransformRequestBodyWithWarnings: tf.fn})
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()}); err != nil {
		t.Fatal(err)
	}
	if len(tf.calls) != 1 {
		t.Fatalf("transform called %d times, want once", len(tf.calls))
	}
	tsCompatWantHelloBody(t, tf.calls[0])
	if calls := srv.calls(); len(calls) != 1 || calls[0]["custom_field"] != "added-by-transform" {
		t.Fatalf("sent bodies %v, want custom_field", calls)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: transformRequestBody > should transform request body in doStream when transformRequestBody is provided
func TestTSPortCompatChatTransformRequestBodyDoStream(t *testing.T) {
	srv := newTSCompatServer(t, "text/event-stream", tsCompatTransformStream)
	tf := &tsCompatTransform{}
	m := tsCompatChatModel(t, srv.URL, Config{TransformRequestBodyWithWarnings: tf.fn})
	st, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := st.Next(); err != nil {
			break
		}
	}
	_ = st.Close()
	if len(tf.calls) != 1 {
		t.Fatalf("transform called %d times, want once", len(tf.calls))
	}
	tsCompatWantHelloBody(t, tf.calls[0])
	if tf.calls[0]["stream"] != true {
		t.Fatalf("transform saw stream = %v, want true", tf.calls[0]["stream"])
	}
	if calls := srv.calls(); len(calls) != 1 || calls[0]["custom_field"] != "added-by-transform" {
		t.Fatalf("sent bodies %v, want custom_field", calls)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: transformRequestBody > should work without transformRequestBody
func TestTSPortCompatChatWithoutTransformRequestBody(t *testing.T) {
	srv := newTSCompatServer(t, "application/json", r90provbTextResponse)
	m := tsCompatChatModel(t, srv.URL, Config{})
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()}); err != nil {
		t.Fatal(err)
	}
	calls := srv.calls()
	if len(calls) != 1 || calls[0]["model"] != "grok-3" {
		t.Fatalf("sent bodies %v, want model grok-3", calls)
	}
	if _, ok := calls[0]["custom_field"]; ok {
		t.Fatalf("custom_field sent without a transform: %v", calls[0])
	}
}

// TS passes a fetch spy and checks it is not called; Go: a loopback server
// that would record any request (no request may reach it).
// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: prepareRequest > should not make a network call
func TestTSPortCompatChatPrepareRequestMakesNoNetworkCall(t *testing.T) {
	srv := newTSCompatServer(t, "application/json", r90provbTextResponse)
	m := tsCompatChatModel(t, srv.URL, Config{})
	if _, _, err := m.PrepareRequest(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()}); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.calls()); n != 0 {
		t.Fatalf("server calls = %d, want 0", n)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: prepareRequest > should apply transformRequestBody and include its warnings
func TestTSPortCompatChatPrepareRequestAppliesTransformAndWarnings(t *testing.T) {
	var calls []map[string]interface{}
	transform := func(body map[string]interface{}) (map[string]interface{}, []types.Warning) {
		calls = append(calls, body)
		out := map[string]interface{}{"custom_field": "added-by-transform"}
		for k, v := range body {
			out[k] = v
		}
		return out, []types.Warning{{Type: "other", Message: "transformed"}}
	}
	m := tsCompatChatModel(t, "http://127.0.0.1:1", Config{IncludeUsage: true, TransformRequestBodyWithWarnings: transform})
	body, warnings, err := m.PrepareRequest(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()})
	if err != nil {
		t.Fatal(err)
	}
	if body["model"] != "grok-3" || body["custom_field"] != "added-by-transform" {
		t.Fatalf("body = %v", body)
	}
	if !reflect.DeepEqual(warnings, []types.Warning{{Type: "other", Message: "transformed"}}) {
		t.Fatalf("warnings = %#v", warnings)
	}
	if len(calls) != 1 {
		t.Fatalf("transform called %d times, want once", len(calls))
	}
	for _, k := range []string{"stream", "stream_options"} {
		if _, ok := calls[0][k]; ok {
			t.Fatalf("transform saw %s: %v", k, calls[0])
		}
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: prepareRequest > should not include stream fields
func TestTSPortCompatChatPrepareRequestHasNoStreamFields(t *testing.T) {
	m := tsCompatChatModel(t, "http://127.0.0.1:1", Config{IncludeUsage: true})
	body, _, err := m.PrepareRequest(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"stream", "stream_options"} {
		if _, ok := body[k]; ok {
			t.Fatalf("prepared body has %s: %v", k, body)
		}
	}
}

// Go's MapReasoning returns (effort, ok); TS returns the effort string.
// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: prepareRequest > should apply mapReasoning
func TestTSPortCompatChatPrepareRequestAppliesMapReasoning(t *testing.T) {
	hook := func(_ types.ReasoningLevel, w *[]types.Warning) (string, bool) {
		*w = append(*w, types.Warning{Type: "other", Message: "mapped reasoning"})
		return "low", true
	}
	m := tsCompatChatModel(t, "http://127.0.0.1:1", Config{MapReasoning: hook})
	high := types.ReasoningHigh
	body, warnings, err := m.PrepareRequest(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt(), Reasoning: &high})
	if err != nil {
		t.Fatal(err)
	}
	if body["reasoning_effort"] != "low" {
		t.Fatalf("reasoning_effort = %v, want low", body["reasoning_effort"])
	}
	found := false
	for _, w := range warnings {
		found = found || reflect.DeepEqual(w, types.Warning{Type: "other", Message: "mapped reasoning"})
	}
	if !found {
		t.Fatalf("warnings = %#v, want the mapped reasoning warning", warnings)
	}
}

// TS model gpt-5; the Go model id is grok-3 (the id does not take part).
// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: doGenerate > response format > should map top-level reasoning with mapReasoning
func TestTSPortCompatChatDoGenerateMapsTopLevelReasoning(t *testing.T) {
	srv := newTSCompatServer(t, "application/json", `{"id":"chatcmpl-95ZTZkhr0mHNKqerQfiwkuox3PHAd","object":"chat.completion","created":1711115037,"model":"gpt-5","choices":[{"index":0,"message":{"role":"assistant","content":"test"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"total_tokens":34,"completion_tokens":30}}`)
	hook := func(r types.ReasoningLevel, w *[]types.Warning) (string, bool) {
		*w = append(*w, types.Warning{Type: "compatibility", Feature: "reasoning"})
		return "mapped-" + string(r), true
	}
	m := tsCompatChatModel(t, srv.URL, Config{MapReasoning: hook})
	xhigh := types.ReasoningXHigh
	res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt(), Reasoning: &xhigh})
	if err != nil {
		t.Fatal(err)
	}
	if calls := srv.calls(); len(calls) != 1 || calls[0]["reasoning_effort"] != "mapped-xhigh" {
		t.Fatalf("sent bodies %v, want reasoning_effort mapped-xhigh", calls)
	}
	found := false
	for _, w := range res.Warnings {
		found = found || reflect.DeepEqual(w, types.Warning{Type: "compatibility", Feature: "reasoning"})
	}
	if !found {
		t.Fatalf("warnings = %#v", res.Warnings)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: doGenerate > should generate distinct IDs for parallel tool calls with empty IDs
func TestTSPortCompatChatDistinctIDsForEmptyToolCallIDs(t *testing.T) {
	srv := newTSCompatServer(t, "application/json", `{"id":"chatcmpl-95ZTZkhr0mHNKqerQfiwkuox3PHAd","object":"chat.completion","created":1711115037,"model":"grok-3","choices":[{"index":0,"message":{"role":"assistant","content":"","tool_calls":[{"id":"","type":"function","function":{"name":"first","arguments":"{\"value\":1}"}},{"id":"","type":"function","function":{"name":"second","arguments":"{\"value\":2}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":4,"total_tokens":34,"completion_tokens":30}}`)
	m := tsCompatChatModel(t, srv.URL, Config{})
	res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("tool calls = %#v, want 2", res.ToolCalls)
	}
	a, b := res.ToolCalls[0].ID, res.ToolCalls[1].ID
	if a == "" || b == "" || a == b {
		t.Fatalf("tool call ids %q, %q: want two distinct non-empty ids", a, b)
	}
}

// tsCompatResponseBody is TS createResponseBody(message, overrides).
func tsCompatResponseBody(t *testing.T, message map[string]interface{}, overrides map[string]interface{}) []byte {
	t.Helper()
	body := map[string]interface{}{
		"id": "chatcmpl-test", "object": "chat.completion", "created": 1711115037, "model": "grok-3",
		"choices": []interface{}{map[string]interface{}{"index": 0, "message": message, "finish_reason": "stop"}},
		"usage":   map[string]interface{}{"prompt_tokens": 4, "total_tokens": 34, "completion_tokens": 30},
	}
	for k, v := range overrides {
		body[k] = v
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func tsCompatI64(v int64) *int64 { return &v }

// TS inline snapshot, field by field (Go splits content into Content, Text
// and ToolCalls; TS usage has no total, Go's TotalTokens is not asserted).
// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should convert reasoning, text, tool calls and prediction tokens
func TestTSPortCompatChatConvertResponseFull(t *testing.T) {
	m := r90provbCompatModel(t, "http://127.0.0.1:1", nil)
	body := tsCompatResponseBody(t, map[string]interface{}{
		"role": "assistant", "content": "Hello!", "reasoning_content": "Thinking...",
		"tool_calls": []interface{}{map[string]interface{}{
			"id": "call_1", "type": "function",
			"function":      map[string]interface{}{"name": "weather", "arguments": `{"location":"SF"}`},
			"extra_content": map[string]interface{}{"google": map[string]interface{}{"thought_signature": "sig-123"}},
		}},
	}, map[string]interface{}{"usage": map[string]interface{}{
		"prompt_tokens": 4, "completion_tokens": 30, "total_tokens": 34,
		"completion_tokens_details": map[string]interface{}{"accepted_prediction_tokens": 5, "rejected_prediction_tokens": 2},
	}})
	res, err := m.ConvertResponse(context.Background(), body, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Go keeps the text in Text and the other parts in Content.
	if !reflect.DeepEqual(res.Content, []types.ContentPart{types.ReasoningContent{Text: "Thinking..."}}) || res.Text != "Hello!" {
		t.Fatalf("content = %#v, text %q", res.Content, res.Text)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "call_1" || res.ToolCalls[0].ToolName != "weather" || res.ToolCalls[0].RawArguments != `{"location":"SF"}` {
		t.Fatalf("tool calls = %#v", res.ToolCalls)
	}
	if got := r90provbJSONValue(t, res.ToolCalls[0].ProviderMetadata); !reflect.DeepEqual(got, map[string]interface{}{"test-provider": map[string]interface{}{"thoughtSignature": "sig-123"}}) {
		t.Fatalf("tool call metadata = %v", got)
	}
	if res.FinishReason != types.FinishReasonStop || res.RawFinishReason != "stop" {
		t.Fatalf("finish = %v / %q", res.FinishReason, res.RawFinishReason)
	}
	if got := r90provbJSONValue(t, res.ProviderMetadata); !reflect.DeepEqual(got, map[string]interface{}{"test-provider": map[string]interface{}{"acceptedPredictionTokens": float64(5), "rejectedPredictionTokens": float64(2)}}) {
		t.Fatalf("provider metadata = %v", got)
	}
	rm := res.ResponseMetadata
	if rm == nil || rm.ID != "chatcmpl-test" || rm.ModelID != "grok-3" || !rm.Timestamp.Equal(time.Date(2024, 3, 22, 13, 43, 57, 0, time.UTC)) {
		t.Fatalf("response = %#v", rm)
	}
	u := res.Usage
	in, out := u.InputDetails, u.OutputDetails
	if u.InputTokens == nil || *u.InputTokens != 4 || in == nil || !reflect.DeepEqual(in.NoCacheTokens, tsCompatI64(4)) || !reflect.DeepEqual(in.CacheReadTokens, tsCompatI64(0)) || in.CacheWriteTokens != nil {
		t.Fatalf("input usage = %v %#v", u.InputTokens, in)
	}
	if u.OutputTokens == nil || *u.OutputTokens != 30 || out == nil || !reflect.DeepEqual(out.TextTokens, tsCompatI64(30)) || !reflect.DeepEqual(out.ReasoningTokens, tsCompatI64(0)) {
		t.Fatalf("output usage = %v %#v", u.OutputTokens, out)
	}
	wantRaw := map[string]interface{}{"completion_tokens": float64(30), "completion_tokens_details": map[string]interface{}{"accepted_prediction_tokens": float64(5), "rejected_prediction_tokens": float64(2)}, "prompt_tokens": float64(4), "total_tokens": float64(34)}
	if got := r90provbJSONValue(t, u.Raw); !reflect.DeepEqual(got, wantRaw) {
		t.Fatalf("raw usage = %v", got)
	}
	if res.Warnings == nil || len(res.Warnings) != 0 {
		t.Fatalf("warnings = %#v, want []", res.Warnings)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should generate an id for tool calls without one
func TestTSPortCompatChatConvertResponseGeneratesToolCallID(t *testing.T) {
	m := r90provbCompatModel(t, "http://127.0.0.1:1", nil)
	body := tsCompatResponseBody(t, map[string]interface{}{"role": "assistant", "tool_calls": []interface{}{map[string]interface{}{
		"type": "function", "function": map[string]interface{}{"name": "weather", "arguments": "{}"},
	}}}, nil)
	res, err := m.ConvertResponse(context.Background(), body, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID == "" {
		t.Fatalf("tool calls = %#v, want one with a generated id", res.ToolCalls)
	}
}

func tsCompatThoughtSignatureBody(t *testing.T) []byte {
	return tsCompatResponseBody(t, map[string]interface{}{"role": "assistant", "tool_calls": []interface{}{map[string]interface{}{
		"id": "call_1", "type": "function", "function": map[string]interface{}{"name": "weather", "arguments": "{}"},
		"extra_content": map[string]interface{}{"google": map[string]interface{}{"thought_signature": "sig-123"}},
	}}}, nil)
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should key provider metadata by the raw provider name by default
func TestTSPortCompatChatConvertResponseRawProviderKey(t *testing.T) {
	m := r90provbCompatModel(t, "http://127.0.0.1:1", nil)
	res, err := m.ConvertResponse(context.Background(), tsCompatThoughtSignatureBody(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.ProviderMetadata["test-provider"]; !ok || len(res.ProviderMetadata) != 1 {
		t.Fatalf("provider metadata keys = %v, want [test-provider]", res.ProviderMetadata)
	}
	if len(res.ToolCalls) != 1 || !reflect.DeepEqual(r90provbJSONValue(t, res.ToolCalls[0].ProviderMetadata), map[string]interface{}{"test-provider": map[string]interface{}{"thoughtSignature": "sig-123"}}) {
		t.Fatalf("tool call metadata = %#v", res.ToolCalls)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should key provider metadata by the camelCase name when providerOptions use it
func TestTSPortCompatChatConvertResponseCamelCaseKey(t *testing.T) {
	m := r90provbCompatModel(t, "http://127.0.0.1:1", nil)
	res, err := m.ConvertResponse(context.Background(), tsCompatThoughtSignatureBody(t), map[string]interface{}{"testProvider": map[string]interface{}{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.ProviderMetadata["testProvider"]; !ok || len(res.ProviderMetadata) != 1 {
		t.Fatalf("provider metadata keys = %v, want [testProvider]", res.ProviderMetadata)
	}
	if len(res.ToolCalls) != 1 || !reflect.DeepEqual(r90provbJSONValue(t, res.ToolCalls[0].ProviderMetadata), map[string]interface{}{"testProvider": map[string]interface{}{"thoughtSignature": "sig-123"}}) {
		t.Fatalf("tool call metadata = %#v", res.ToolCalls)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should call metadataExtractor with the unvalidated body
func TestTSPortCompatChatConvertResponseCallsExtractorWithUnvalidatedBody(t *testing.T) {
	ex := &r90provbExtractor{}
	m := r90provbCompatModel(t, "http://127.0.0.1:1", ex)
	body := tsCompatResponseBody(t, map[string]interface{}{"role": "assistant", "content": "Hello!"}, map[string]interface{}{"test_field": "unknown-field"})
	res, err := m.ConvertResponse(context.Background(), body, nil)
	if err != nil {
		t.Fatal(err)
	}
	var want interface{}
	_ = json.Unmarshal(body, &want)
	if ex.calls != 1 || !reflect.DeepEqual(r90provbJSONValue(t, ex.parsed), want) {
		t.Fatalf("extractor calls %d with %v, want once with the body", ex.calls, ex.parsed)
	}
	if got := r90provbJSONValue(t, res.ProviderMetadata); !reflect.DeepEqual(got, map[string]interface{}{"test-provider": map[string]interface{}{"value": "extracted"}}) {
		t.Fatalf("provider metadata = %v", got)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should convert content arrays with text and thinking parts
func TestTSPortCompatChatConvertResponseContentArrays(t *testing.T) {
	m := r90provbCompatModel(t, "http://127.0.0.1:1", nil)
	body := tsCompatResponseBody(t, map[string]interface{}{"role": "assistant", "content": []interface{}{
		map[string]interface{}{"type": "thinking", "thinking": []interface{}{map[string]interface{}{"type": "text", "text": "Let me think."}}},
		map[string]interface{}{"type": "text", "text": "Answer."},
	}}, nil)
	res, err := m.ConvertResponse(context.Background(), body, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Go keeps the text in Text and the other parts in Content.
	want := []types.ContentPart{types.ReasoningContent{Text: "Let me think."}}
	if !reflect.DeepEqual(res.Content, want) || res.Text != "Answer." {
		t.Fatalf("content = %#v, text %q; want %#v and Answer.", res.Content, res.Text, want)
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should throw InvalidResponseDataError when there are no choices
func TestTSPortCompatChatConvertResponseNoChoices(t *testing.T) {
	m := r90provbCompatModel(t, "http://127.0.0.1:1", nil)
	body := tsCompatResponseBody(t, map[string]interface{}{}, map[string]interface{}{"choices": []interface{}{}})
	_, err := m.ConvertResponse(context.Background(), body, nil)
	var ide *providererrors.InvalidResponseDataError
	if !errors.As(err, &ide) || ide.Message != "Response did not contain any choices." {
		t.Fatalf("err = %v, want InvalidResponseDataError", err)
	}
	var want interface{}
	_ = json.Unmarshal(body, &want)
	if !reflect.DeepEqual(ide.Data, want) {
		t.Fatalf("data = %#v, want the body", ide.Data)
	}
}

// TS TypeValidationError is a *providererrors.ValidationError in Go.
// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should throw TypeValidationError for an invalid body (%s)
func TestTSPortCompatChatConvertResponseInvalidBody(t *testing.T) {
	m := r90provbCompatModel(t, "http://127.0.0.1:1", nil)
	for name, body := range map[string]string{"invalid choices": `{"choices":"nope"}`, "null": `null`} {
		t.Run(name, func(t *testing.T) {
			_, err := m.ConvertResponse(context.Background(), []byte(body), nil)
			var ve *providererrors.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %T %v, want a validation error", err, err)
			}
		})
	}
}

// TS answers with the xai-text fixture (doGenerate) or its chunks
// (doStream); the answer is not asserted, so a text answer of the same shape
// stands in.
// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: file references (%s) > should resolve file IDs using the provider name even with camelCase options
func TestTSPortCompatChatFileReferencesUseTheProviderName(t *testing.T) {
	opts := func() *provider.GenerateOptions {
		return &provider.GenerateOptions{
			Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
				MediaType: "application/pdf",
				FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{
					"test-provider": "file-pdf-123", "testProvider": "file-wrong-provider",
				}},
			}}}}},
			ProviderOptions: map[string]interface{}{"testProvider": map[string]interface{}{"user": "test-user"}},
		}
	}
	want := []interface{}{map[string]interface{}{"role": "user", "content": []interface{}{
		map[string]interface{}{"type": "file", "file": map[string]interface{}{"file_id": "file-pdf-123"}},
	}}}
	for _, method := range []string{"doGenerate", "doStream"} {
		t.Run(method, func(t *testing.T) {
			var srv *tsCompatServer
			if method == "doGenerate" {
				srv = newTSCompatServer(t, "application/json", r90provbTextResponse)
			} else {
				srv = newTSCompatServer(t, "text/event-stream", tsCompatTransformStream)
			}
			m := r90provbCompatModel(t, srv.URL, nil)
			if method == "doGenerate" {
				if _, err := m.DoGenerate(context.Background(), opts()); err != nil {
					t.Fatal(err)
				}
			} else {
				st, err := m.DoStream(context.Background(), opts())
				if err != nil {
					t.Fatal(err)
				}
				for {
					if _, err := st.Next(); err != nil {
						break
					}
				}
				_ = st.Close()
			}
			calls := srv.calls()
			if len(calls) != 1 || !reflect.DeepEqual(calls[0]["messages"], want) {
				t.Fatalf("sent messages %v, want the test-provider file id", calls)
			}
		})
	}
}

// TS: packages/openai-compatible/src/chat/openai-compatible-chat-language-model.test.ts :: convertResponse > should use a custom convertUsage
func TestTSPortCompatChatConvertResponseCustomConvertUsage(t *testing.T) {
	in, out := int64(1), int64(2)
	want := types.Usage{InputTokens: &in, OutputTokens: &out}
	for _, stream := range []bool{false, true} {
		calls := 0
		var seen map[string]interface{}
		hook := func(u map[string]interface{}) types.Usage { calls++; seen = u; return want }
		var got types.Usage
		if !stream {
			m := tsCompatChatModel(t, "http://127.0.0.1:1", Config{ConvertUsage: hook})
			res, err := m.ConvertResponse(context.Background(), tsCompatResponseBody(t, map[string]interface{}{"role": "assistant", "content": "Hello!"}, nil), nil)
			if err != nil {
				t.Fatal(err)
			}
			got = res.Usage
		} else {
			srv := newTSCompatServer(t, "text/event-stream", tsCompatTransformStream)
			m := tsCompatChatModel(t, srv.URL, Config{ConvertUsage: hook, IncludeUsage: true})
			s, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()})
			if err != nil {
				t.Fatal(err)
			}
			for {
				c, err := s.Next()
				if err != nil {
					break
				}
				if c.Usage != nil {
					got = *c.Usage
				}
			}
		}
		if calls != 1 || got.InputTokens == nil || *got.InputTokens != 1 || got.OutputTokens == nil || *got.OutputTokens != 2 {
			t.Fatalf("stream=%v calls=%d usage=%+v", stream, calls, got)
		}
		if seen["prompt_tokens"] == nil {
			t.Fatalf("stream=%v hook input = %v", stream, seen)
		}
	}
}
