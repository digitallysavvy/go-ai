package googlevertex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Hand ports of the Vertex-setting cases of
// packages/google/src/google-language-model.test.ts. TS builds a
// GoogleLanguageModel with provider "google.vertex.chat" and baseURL
// https://generativelanguage.googleapis.com/v1beta; a Go caller reaches the
// same shared Gemini model through googlevertex.New (explicit BaseURL is used
// verbatim, so the request URL is the TS one). The TS x-goog-api-key header
// has no counterpart: googlevertex authenticates with a Bearer token.
// Everything goes through a fake RoundTripper; no network.

const tsVertexBase = "https://generativelanguage.googleapis.com/v1beta"

type tsVertexCapture struct {
	mu     sync.Mutex
	reqs   []*http.Request
	bodies [][]byte
	resp   string
	sse    bool
}

func (c *tsVertexCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	var sent []byte
	if r.Body != nil {
		sent, _ = io.ReadAll(r.Body)
	}
	c.mu.Lock()
	c.reqs = append(c.reqs, r)
	c.bodies = append(c.bodies, sent)
	c.mu.Unlock()
	ct := "application/json"
	if c.sse {
		ct = "text/event-stream"
	}
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(strings.NewReader(c.resp)), Request: r}, nil
}

func (c *tsVertexCapture) body(t *testing.T) map[string]any {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.bodies) == 0 {
		t.Fatal("no request was sent")
	}
	var m map[string]any
	if err := json.Unmarshal(c.bodies[0], &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func (c *tsVertexCapture) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.reqs)
}

func tsVertexModel(t *testing.T, modelID, resp string, sse bool) (provider.LanguageModel, *tsVertexCapture) {
	t.Helper()
	c := &tsVertexCapture{resp: resp, sse: sse}
	p, err := New(Config{Project: "p", Location: "l", AccessToken: "test-token", BaseURL: tsVertexBase, HTTPClient: &http.Client{Transport: c}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.LanguageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	return m, c
}

const tsVertexSafety = `[{"category":"HARM_CATEGORY_SEXUALLY_EXPLICIT","probability":"NEGLIGIBLE"},{"category":"HARM_CATEGORY_HATE_SPEECH","probability":"NEGLIGIBLE"},{"category":"HARM_CATEGORY_HARASSMENT","probability":"NEGLIGIBLE"},{"category":"HARM_CATEGORY_DANGEROUS_CONTENT","probability":"NEGLIGIBLE"}]`

const tsVertexDoneResponse = `{"candidates":[{"content":{"parts":[{"text":"done"}],"role":"model"},"finishReason":"STOP","index":0}]}`

func tsVertexHello() types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}
}

func tsVertexToolPrompt(blocks ...types.ToolResultContentBlock) types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
		ToolCallID: "testCallId", ToolName: "viewFiles",
		Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: blocks},
	}}}}}
}

func jsonEq(t *testing.T, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should omit function call IDs from Vertex requests
func TestTSPortVertexOmitsFunctionCallIDs(t *testing.T) {
	m, c := tsVertexModel(t, "gemini-pro", `{"candidates":[{"content":{"parts":[{"text":"done"}],"role":"model"},"finishReason":"STOP"}]}`, false)
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Look up the answer."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_repro_1", ToolName: "lookup", Arguments: map[string]interface{}{"query": "vertex function id repro"}}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call_repro_1", ToolName: "lookup",
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"answer": "known"}}}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	contents := c.body(t)["contents"].([]any)
	jsonEq(t, contents[1].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionCall"], map[string]any{"name": "lookup", "args": map[string]any{"query": "vertex function id repro"}})
	jsonEq(t, contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"], map[string]any{"name": "lookup", "response": map[string]any{"name": "lookup", "content": map[string]any{"answer": "known"}}})
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should forward supported Vertex tool result URLs as function response file data
func TestTSPortVertexForwardsSupportedToolResultURLs(t *testing.T) {
	m, c := tsVertexModel(t, "gemini-3.7-flash", tsVertexDoneResponse, false)
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsVertexToolPrompt(
		types.TextContentBlock{Text: "hero.png activated"},
		types.FileContentBlock{URL: "gs://example-bucket/renditions/hero.png", MediaType: "image/png"},
	)})
	if err != nil {
		t.Fatal(err)
	}
	jsonEq(t, c.body(t)["contents"].([]any)[0], map[string]any{"role": "user", "parts": []any{map[string]any{"functionResponse": map[string]any{
		"name": "viewFiles", "response": map[string]any{"name": "viewFiles", "content": "hero.png activated"},
		"parts": []any{map[string]any{"fileData": map[string]any{"mimeType": "image/png", "fileUri": "gs://example-bucket/renditions/hero.png"}}},
	}}}})
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should forward supported Vertex %s tool result URLs as function response file data
func TestTSPortVertexForwardsSupportedToolResultURLsByMediaType(t *testing.T) {
	for _, mt := range []string{"image/png", "image/jpeg", "image/webp", "application/pdf", "text/plain"} {
		t.Run(mt, func(t *testing.T) {
			m, c := tsVertexModel(t, "gemini-3.7-flash", tsVertexDoneResponse, false)
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsVertexToolPrompt(
				types.FileContentBlock{URL: "gs://example-bucket/result", MediaType: mt})})
			if err != nil {
				t.Fatal(err)
			}
			parts := c.body(t)["contents"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)["parts"]
			jsonEq(t, parts, []any{map[string]any{"fileData": map[string]any{"mimeType": mt, "fileUri": "gs://example-bucket/result"}}})
		})
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should not forward unsupported Vertex %s tool result URLs
func TestTSPortVertexRejectsUnsupportedToolResultURLsByMediaType(t *testing.T) {
	for _, mt := range []string{"video/mp4", "image/png-not-supported", "application/pdf-not-supported"} {
		t.Run(mt, func(t *testing.T) {
			m, c := tsVertexModel(t, "gemini-3.7-flash", tsVertexDoneResponse, false)
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsVertexToolPrompt(
				types.FileContentBlock{URL: "gs://example-bucket/result", MediaType: mt})})
			if err == nil || !strings.Contains(err.Error(), "URL scheme must be http, https, or data, got gs:") {
				t.Fatalf("err = %v", err)
			}
			if c.calls() != 0 {
				t.Fatalf("calls = %d, want 0", c.calls())
			}
		})
	}
}

func tsVertexGenerate(t *testing.T, modelID, resp string, opts *provider.GenerateOptions) (*types.GenerateResult, *tsVertexCapture) {
	t.Helper()
	m, c := tsVertexModel(t, modelID, resp, false)
	if opts.Prompt.Messages == nil && opts.Prompt.Text == "" {
		opts.Prompt = tsVertexHello()
	}
	r, err := m.DoGenerate(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return r, c
}

const tsVertexTextResponse = `{"candidates":[{"content":{"parts":[{"text":"test response"}],"role":"model"},"finishReason":"STOP"}]}`

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should send sharedRequestType as X-Vertex-AI-LLM-Shared-Request-Type header on Vertex
func TestTSPortVertexSharedRequestTypeHeader(t *testing.T) {
	_, c := tsVertexGenerate(t, "gemini-pro", tsVertexTextResponse, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"sharedRequestType": "flex"}}})
	if got := c.reqs[0].Header.Get("x-vertex-ai-llm-shared-request-type"); got != "flex" {
		t.Fatalf("header = %q", got)
	}
	if _, ok := c.body(t)["serviceTier"]; ok {
		t.Fatal("body has serviceTier")
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should send requestType as X-Vertex-AI-LLM-Request-Type header on Vertex
func TestTSPortVertexRequestTypeHeader(t *testing.T) {
	_, c := tsVertexGenerate(t, "gemini-pro", tsVertexTextResponse, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"sharedRequestType": "priority", "requestType": "shared"}}})
	if got := c.reqs[0].Header.Get("x-vertex-ai-llm-shared-request-type"); got != "priority" {
		t.Fatalf("shared header = %q", got)
	}
	if got := c.reqs[0].Header.Get("x-vertex-ai-llm-request-type"); got != "shared" {
		t.Fatalf("request-type header = %q", got)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should warn and drop serviceTier on Vertex provider
func TestTSPortVertexWarnsAndDropsServiceTier(t *testing.T) {
	r, c := tsVertexGenerate(t, "gemini-pro", tsVertexTextResponse, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"serviceTier": "priority"}}})
	if _, ok := c.body(t)["serviceTier"]; ok {
		t.Fatal("body has serviceTier")
	}
	if got := c.reqs[0].Header.Get("x-vertex-ai-llm-shared-request-type"); got != "" {
		t.Fatalf("shared header = %q", got)
	}
	for _, w := range r.Warnings {
		if w.Type == "other" && strings.Contains(w.Message+w.Details, "'serviceTier' is a Gemini API option") {
			return
		}
	}
	t.Fatalf("warnings = %+v", r.Warnings)
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should pass penalty settings for Vertex Gemini 2.5 models
func TestTSPortVertexPenaltySettingsGemini25(t *testing.T) {
	half := 0.5
	r, c := tsVertexGenerate(t, "gemini-2.5-flash", tsVertexTextResponse, &provider.GenerateOptions{FrequencyPenalty: &half, PresencePenalty: &half})
	gc := c.body(t)["generationConfig"].(map[string]any)
	if gc["frequencyPenalty"] != 0.5 || gc["presencePenalty"] != 0.5 {
		t.Fatalf("generationConfig = %v", gc)
	}
	if len(r.Warnings) != 0 {
		t.Fatalf("warnings = %+v", r.Warnings)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should pass imageConfig.personGeneration, imageConfig.prominentPeople and imageConfig.imageOutputOptions on Vertex
func TestTSPortVertexImageConfigVertexOnlyFields(t *testing.T) {
	r, c := tsVertexGenerate(t, "gemini-pro", tsVertexTextResponse, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"imageConfig": map[string]interface{}{
		"aspectRatio": "16:9", "personGeneration": "ALLOW_ADULT", "prominentPeople": "BLOCK_PROMINENT_PEOPLE",
		"imageOutputOptions": map[string]interface{}{"mimeType": "image/jpeg", "compressionQuality": 75},
	}}}})
	jsonEq(t, c.body(t)["generationConfig"].(map[string]any)["imageConfig"], map[string]any{
		"aspectRatio": "16:9", "personGeneration": "ALLOW_ADULT", "prominentPeople": "BLOCK_PROMINENT_PEOPLE",
		"imageOutputOptions": map[string]any{"mimeType": "image/jpeg", "compressionQuality": 75},
	})
	if len(r.Warnings) != 0 {
		t.Fatalf("warnings = %+v", r.Warnings)
	}
}

func tsVertexMetaResponse(parts string, extra string) string {
	return `{"candidates":[{"content":{"parts":` + parts + `,"role":"model"},"finishReason":"STOP","safetyRatings":` + tsVertexSafety + extra + `}],"promptFeedback":{"safetyRatings":` + tsVertexSafety + `},"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3}}`
}

func metaKeys(t *testing.T, raw any) map[string]any {
	t.Helper()
	var b []byte
	switch v := raw.(type) {
	case json.RawMessage:
		b = v
	default:
		b, _ = json.Marshal(v)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("metadata %s: %v", b, err)
	}
	return m
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > providerMetadata key based on provider string > should use "vertex" as providerMetadata key when provider includes "vertex"
func TestTSPortVertexProviderMetadataKey(t *testing.T) {
	r, _ := tsVertexGenerate(t, "gemini-pro", tsVertexMetaResponse(`[{"text":"Hello!"}]`, `,"groundingMetadata":{"webSearchQueries":["test query"]}`), &provider.GenerateOptions{})
	md := metaKeys(t, r.ProviderMetadata)
	if _, ok := md["google"]; ok {
		t.Fatalf("metadata has google key: %v", md)
	}
	v, ok := md["vertex"].(map[string]any)
	if !ok {
		t.Fatalf("no vertex key: %v", md)
	}
	for _, k := range []string{"promptFeedback", "groundingMetadata", "safetyRatings"} {
		if v[k] == nil {
			t.Fatalf("vertex metadata lacks %s: %v", k, v)
		}
	}
	if _, ok := v["safetyRatings"].([]any); !ok {
		t.Fatalf("safetyRatings is not an array: %v", v["safetyRatings"])
	}
}

func firstContentMeta(t *testing.T, r *types.GenerateResult, kind string) map[string]any {
	t.Helper()
	for _, p := range r.Content {
		switch v := p.(type) {
		case types.ReasoningContent:
			if kind == "reasoning" {
				return metaKeys(t, v.ProviderMetadata)
			}
		case types.ToolCallContent:
			if kind == "tool-call" {
				return metaKeys(t, v.ProviderMetadata)
			}
		}
	}
	t.Fatalf("no %s part in %+v", kind, r.Content)
	return nil
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > providerMetadata key based on provider string > should use "vertex" as providerMetadata key in thoughtSignature content when provider includes "vertex"
func TestTSPortVertexProviderMetadataKeyThoughtSignature(t *testing.T) {
	r, _ := tsVertexGenerate(t, "gemini-pro", tsVertexMetaResponse(`[{"text":"thinking...","thought":true,"thoughtSignature":"sig123"},{"text":"Final answer"}]`, ``), &provider.GenerateOptions{})
	md := firstContentMeta(t, r, "reasoning")
	if _, ok := md["google"]; ok {
		t.Fatalf("has google key: %v", md)
	}
	if v, _ := md["vertex"].(map[string]any); v["thoughtSignature"] != "sig123" {
		t.Fatalf("metadata = %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > providerMetadata key based on provider string > should use "vertex" as providerMetadata key in tool call content when provider includes "vertex"
func TestTSPortVertexProviderMetadataKeyToolCall(t *testing.T) {
	r, _ := tsVertexGenerate(t, "gemini-pro", tsVertexMetaResponse(`[{"functionCall":{"name":"test-tool","args":{"value":"test"}},"thoughtSignature":"tool_sig"}]`, ``), &provider.GenerateOptions{})
	md := firstContentMeta(t, r, "tool-call")
	if _, ok := md["google"]; ok {
		t.Fatalf("has google key: %v", md)
	}
	if v, _ := md["vertex"].(map[string]any); v["thoughtSignature"] != "tool_sig" {
		t.Fatalf("metadata = %v", md)
	}
}

func tsVertexSSE(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString("data: " + e + "\n\n")
	}
	return b.String()
}

func tsVertexStream(t *testing.T, modelID, resp string, opts *provider.GenerateOptions) ([]*provider.StreamChunk, *tsVertexCapture) {
	t.Helper()
	m, c := tsVertexModel(t, modelID, resp, true)
	opts.Prompt = tsVertexHello()
	return streamAll(t, m, opts), c
}

var tsVertexFnTool = types.Tool{Name: "test-tool", Parameters: map[string]any{
	"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}},
	"required": []any{"value"}, "additionalProperties": false, "$schema": "http://json-schema.org/draft-07/schema#"}}

var tsVertexHelloStream = tsVertexSSE(`{"candidates":[{"content":{"parts":[{"text":"Hello"}],"role":"model"},"finishReason":"STOP","safetyRatings":` + tsVertexSafety + `}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`)

// TS: packages/google/src/google-language-model.test.ts :: doStream > should omit server-side tool invocation flag for Vertex Gemini 3
func TestTSPortVertexStreamOmitsServerSideToolInvocationFlag(t *testing.T) {
	chunks, c := tsVertexStream(t, "gemini-3-pro-preview", tsVertexHelloStream, &provider.GenerateOptions{Tools: []types.Tool{
		tsVertexFnTool,
		{Type: types.ToolTypeProviderDefined, ProviderID: "google.google_search", Name: "google_search"},
	}})
	body := c.body(t)
	jsonEq(t, body["toolConfig"], map[string]any{"functionCallingConfig": map[string]any{"mode": "VALIDATED"}})
	jsonEq(t, body["tools"], []any{
		map[string]any{"googleSearch": map[string]any{}},
		map[string]any{"functionDeclarations": []any{map[string]any{"description": "", "name": "test-tool", "parametersJsonSchema": map[string]any{
			"$schema": "http://json-schema.org/draft-07/schema#", "additionalProperties": false,
			"properties": map[string]any{"value": map[string]any{"type": "string"}}, "required": []any{"value"}, "type": "object"}}}},
	})
	if len(chunks) == 0 || chunks[0].Type != provider.ChunkTypeStreamStart || len(chunks[0].Warnings) != 0 {
		t.Fatalf("first chunk = %+v", chunks)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doStream > should send streamFunctionCallArguments in toolConfig when provider option is set with Vertex provider
func TestTSPortVertexStreamFunctionCallArgumentsToolConfig(t *testing.T) {
	_, c := tsVertexStream(t, "gemini-pro", tsVertexHelloStream, &provider.GenerateOptions{Tools: []types.Tool{tsVertexFnTool},
		ProviderOptions: map[string]interface{}{"vertex": map[string]interface{}{"streamFunctionCallArguments": true}}})
	jsonEq(t, c.body(t)["toolConfig"], map[string]any{"functionCallingConfig": map[string]any{"streamFunctionCallArguments": true}})
}

// TS: packages/google/src/google-language-model.test.ts :: doStream > providerMetadata key based on provider string > should use "vertex" as providerMetadata key in streaming reasoning events when provider includes "vertex"
func TestTSPortVertexStreamProviderMetadataKeyReasoning(t *testing.T) {
	resp := tsVertexSSE(
		`{"candidates":[{"content":{"parts":[{"text":"thinking...","thought":true,"thoughtSignature":"stream_sig"}],"role":"model"}}]}`,
		`{"candidates":[{"content":{"parts":[{"text":"Final answer"}],"role":"model"},"finishReason":"STOP","safetyRatings":`+tsVertexSafety+`}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3}}`)
	chunks, _ := tsVertexStream(t, "gemini-pro", resp, &provider.GenerateOptions{})
	check := func(typ provider.ChunkType, wantSig bool) {
		for _, ch := range chunks {
			if ch.Type != typ {
				continue
			}
			md := metaKeys(t, ch.ProviderMetadata)
			if _, ok := md["google"]; ok {
				t.Fatalf("%s has google key: %v", typ, md)
			}
			v, ok := md["vertex"].(map[string]any)
			if !ok {
				t.Fatalf("%s has no vertex key: %v", typ, md)
			}
			if wantSig && v["thoughtSignature"] != "stream_sig" {
				t.Fatalf("%s metadata = %v", typ, md)
			}
			return
		}
		t.Fatalf("no %s chunk", typ)
	}
	check(provider.ChunkTypeReasoningStart, true)
	check(provider.ChunkTypeReasoning, false)
}

func tsVertexPartialArgsStream(chunks ...string) string {
	var evs []string
	for _, fc := range chunks {
		evs = append(evs, `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":`+fc+`}]}}]}`)
	}
	evs = append(evs, `{"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP"}]}`)
	return tsVertexSSE(evs...)
}

func tsVertexStreamedToolInput(t *testing.T, resp string) (deltas string, calls []string) {
	t.Helper()
	m, _ := tsVertexModel(t, "gemini-pro", resp, true)
	chunks := streamAll(t, m, &provider.GenerateOptions{
		Prompt:          tsVertexHello(),
		Tools:           []types.Tool{{Name: "t", Parameters: map[string]any{"type": "object", "properties": map[string]any{}}}},
		ProviderOptions: map[string]interface{}{"vertex": map[string]interface{}{"streamFunctionCallArguments": true}},
	})
	for _, c := range chunks {
		switch c.Type {
		case provider.ChunkTypeToolInputDelta:
			deltas += c.Text
		case provider.ChunkTypeToolCall:
			calls = append(calls, chunkInput(c))
		}
	}
	return
}

// TS: packages/google/src/google-language-model.test.ts :: doStream > streaming-tool-call-empty-container-arguments > should keep empty arrays and objects in streamed function call arguments
func TestTSPortVertexStreamEmptyContainerArguments(t *testing.T) {
	deltas, calls := tsVertexStreamedToolInput(t, tsVertexPartialArgsStream(
		`{"name":"t","willContinue":true}`,
		`{"partialArgs":[{"jsonPath":"$.id","stringValue":"x"}],"willContinue":true}`,
		`{"partialArgs":[{"jsonPath":"$.emptyArr[]"}],"willContinue":true}`,
		`{"partialArgs":[{"jsonPath":"$.emptyObj"}],"willContinue":true}`,
		`{"partialArgs":[{"jsonPath":"$.nested.tags[]"}],"willContinue":true}`,
		`{"partialArgs":[{"jsonPath":"$.zero","numberValue":0}]}`,
	))
	want := `{"id":"x","emptyArr":[],"emptyObj":{},"nested":{"tags":[]},"zero":0}`
	if deltas != want {
		t.Fatalf("input deltas = %s", deltas)
	}
	if len(calls) != 1 || calls[0] != want {
		t.Fatalf("tool calls = %q", calls)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doStream > streaming-tool-call-sparse-array-arguments > should skip streamed array indexes that leave a gap
func TestTSPortVertexStreamSparseArrayArguments(t *testing.T) {
	deltas, calls := tsVertexStreamedToolInput(t, tsVertexPartialArgsStream(
		`{"name":"t","willContinue":true}`,
		`{"partialArgs":[{"jsonPath":"$.items[0]","stringValue":"a"}],"willContinue":true}`,
		`{"partialArgs":[{"jsonPath":"$.items[20000000]","stringValue":"b"}],"willContinue":true}`,
		`{"partialArgs":[{"jsonPath":"$.items[1]","stringValue":"c"}]}`,
	))
	want := `{"items":["a","c"]}`
	if len(calls) != 1 || len(calls[0]) != len(want) || calls[0] != want {
		t.Fatalf("tool calls = %q", calls)
	}
	if deltas != want {
		t.Fatalf("input deltas = %s", deltas)
	}
}

// TS: packages/google/src/google-speech-model.test.ts :: doGenerate > should read provider options under `googleVertex` for a Vertex provider
// TS builds GoogleSpeechModel with provider google.vertex.speech; the Go
// caller reaches it through googlevertex.Provider.SpeechModel. The request
// body is compared whole (toStrictEqual); the PCM response is the TS default.
func TestTSPortVertexSpeechReadsGoogleVertexOptions(t *testing.T) {
	c := &tsVertexCapture{resp: `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/L16;rate=24000","data":"AQIDBAUGBwg="}}]}}]}`}
	p, err := New(Config{Project: "p", Location: "l", AccessToken: "test-token", BaseURL: tsVertexBase, HTTPClient: &http.Client{Transport: c}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.SpeechModel("gemini-2.5-flash-preview-tts")
	if err != nil {
		t.Fatal(err)
	}
	multi := map[string]interface{}{"speakerVoiceConfigs": []interface{}{
		map[string]interface{}{"speaker": "Joe", "voiceConfig": map[string]interface{}{"prebuiltVoiceConfig": map[string]interface{}{"voiceName": "Kore"}}},
		map[string]interface{}{"speaker": "Jane", "voiceConfig": map[string]interface{}{"prebuiltVoiceConfig": map[string]interface{}{"voiceName": "Puck"}}},
	}}
	r, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Joe: Hi. Jane: Hello.", Language: "en-US",
		ProviderOptions: map[string]interface{}{"googleVertex": map[string]interface{}{"multiSpeakerVoiceConfig": multi}}})
	if err != nil {
		t.Fatal(err)
	}
	jsonEq(t, c.body(t), map[string]any{
		"contents":         []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Joe: Hi. Jane: Hello."}}}},
		"generationConfig": map[string]any{"responseModalities": []any{"AUDIO"}, "speechConfig": map[string]any{"languageCode": "en-US", "multiSpeakerVoiceConfig": multi}},
	})
	if len(r.Warnings) != 0 {
		t.Fatalf("warnings = %+v", r.Warnings)
	}
}
