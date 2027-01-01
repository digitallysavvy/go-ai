package quiverai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tslmUsage is the TS createResponse usage object, with cache_write_tokens.
func tslmUsage() map[string]interface{} {
	return map[string]interface{}{
		"input_tokens":          20,
		"input_tokens_details":  map[string]interface{}{"cached_tokens": 5, "cache_write_tokens": 3},
		"output_tokens":         12,
		"output_tokens_details": map[string]interface{}{"reasoning_tokens": 4},
		"total_tokens":          32,
	}
}

func tslmResponse(output []map[string]interface{}, status string, extra map[string]interface{}) map[string]interface{} {
	body := quiverResponse(output, status, extra)
	body["usage"] = tslmUsage()
	return body
}

type tslmCapture struct {
	header http.Header
	path   string
	body   map[string]interface{}
}

// tslmServer answers every request with handler after recording it.
func tslmServer(t *testing.T, handler func(w http.ResponseWriter)) (*Provider, *tslmCapture) {
	t.Helper()
	c := &tslmCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.header, c.path = r.Header.Clone(), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&c.body)
		handler(w)
	}))
	t.Cleanup(srv.Close)
	return New(Config{APIKey: "test-api-key", BaseURL: srv.URL}), c
}

func tslmJSON(body map[string]interface{}) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
}

func tslmSSE(events ...map[string]interface{}) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		writeSSE(w, events)
	}
}

func tslmI64(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

func tslmUsageOK(t *testing.T, u *types.Usage) {
	t.Helper()
	if u == nil || u.InputDetails == nil || u.OutputDetails == nil ||
		tslmI64(u.InputTokens) != 20 || tslmI64(u.InputDetails.NoCacheTokens) != 12 || tslmI64(u.InputDetails.CacheReadTokens) != 5 || tslmI64(u.InputDetails.CacheWriteTokens) != 3 ||
		tslmI64(u.OutputTokens) != 12 || tslmI64(u.OutputDetails.TextTokens) != 8 || tslmI64(u.OutputDetails.ReasoningTokens) != 4 {
		t.Fatalf("usage = %+v / %+v / %+v", u, u.InputDetails, u.OutputDetails)
	}
}

func tslmUserAgentOnce(t *testing.T, h http.Header) {
	t.Helper()
	if ua := h.Get("User-Agent"); strings.Count(ua, "ai-sdk-quiverai/") != 1 {
		t.Fatalf("User-Agent = %q, want ai-sdk-quiverai/ once", ua)
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > workflow serialization > preserves model settings, authentication, and QuiverAI request policy
func TestTSPortLanguageModelWorkflowPreservesPolicy(t *testing.T) {
	// Go adaptation: the API key is never serialized, so the restored model
	// reads it from QUIVERAI_API_KEY at call time; every other setting
	// (base URL, headers, provider name, model id, request policy) must survive.
	t.Setenv("QUIVERAI_API_KEY", "test-api-key")
	c := &tslmCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.header, c.path = r.Header.Clone(), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&c.body)
		tslmJSON(tslmResponse(nil, "", nil))(w)
	}))
	defer srv.Close()
	model, err := New(Config{BaseURL: srv.URL + "/quiverai/", Headers: map[string]string{"x-custom": "custom-value"}}).LanguageModel("arrow-2-telos")
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := provider.SerializeModel(model)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := provider.DeserializeModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	if restored.ModelID() != "arrow-2-telos" || restored.Provider() != "quiverai.responses" {
		t.Fatalf("restored = %q / %q", restored.ModelID(), restored.Provider())
	}
	prompt := quiverPrompt("Create an icon.")
	_, err = restored.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt, ProviderOptions: map[string]interface{}{"quiverai": map[string]interface{}{"reasoningEffort": "max"}}})
	if !providererrors.IsInvalidArgumentError(err) {
		t.Fatalf("err = %v, want InvalidArgumentError", err)
	}
	res, err := restored.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:          prompt,
		ProviderOptions: map[string]interface{}{"quiverai": map[string]interface{}{"reasoningEffort": "high"}},
		ResponseFormat:  &provider.ResponseFormat{Type: "json", Schema: json.RawMessage(`{"type":"object"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range res.Warnings {
		if w.Type == "unsupported" && w.Feature == "responseFormat" {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %+v", res.Warnings)
	}
	reasoning, _ := c.body["reasoning"].(map[string]interface{})
	if c.path != "/quiverai/responses" || c.header.Get("Authorization") != "Bearer test-api-key" || c.header.Get("x-custom") != "custom-value" ||
		c.body["model"] != "arrow-2-telos" || reasoning["effort"] != "high" {
		t.Fatalf("path = %q header = %v body = %v", c.path, c.header, c.body)
	}
	if _, ok := c.body["text"]; ok {
		t.Fatal("text field sent")
	}
	tslmUserAgentOnce(t, c.header)
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > preserves flat QuiverAI HTTP error details
func TestTSPortLanguageModelFlatHTTPErrorDetails(t *testing.T) {
	p, _ := tslmServer(t, func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": 503, "code": "service_unavailable", "message": "Model capacity is temporarily unavailable.", "request_id": "req_1"})
	})
	model, _ := p.LanguageModel("arrow-2")
	_, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: quiverPrompt("Create an icon.")})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T %v", err, err)
	}
	want := quiverAPIError{Status: 503, Code: "service_unavailable", Message: "Model capacity is temporarily unavailable.", RequestID: "req_1"}
	if pe.Message != want.Message || pe.StatusCode != 503 || !pe.IsRetryable() || !reflect.DeepEqual(pe.Data, want) {
		t.Fatalf("err = %#v", pe)
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > uses response error status codes for retry classification
func TestTSPortLanguageModelResponseErrorStatusCode(t *testing.T) {
	p, _ := tslmServer(t, tslmJSON(tslmResponse(nil, "failed", map[string]interface{}{
		"error": map[string]interface{}{"code": "service_unavailable", "message": "Try again later.", "status_code": 503},
	})))
	model, _ := p.LanguageModel("arrow-2")
	_, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: quiverPrompt("Create an icon.")})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) || pe.Message != "Try again later." || pe.StatusCode != 503 || !pe.IsRetryable() {
		t.Fatalf("err = %#v", err)
	}
	raw, _ := json.Marshal(pe.Data)
	var data map[string]interface{}
	_ = json.Unmarshal(raw, &data)
	if data["code"] != "service_unavailable" || data["message"] != "Try again later." || data["status_code"] != float64(503) || len(data) != 3 {
		t.Fatalf("Data = %s", raw)
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > generates text through the stateless Responses endpoint
func TestTSPortLanguageModelGeneratesText(t *testing.T) {
	p, c := tslmServer(t, tslmJSON(tslmResponse([]map[string]interface{}{{
		"id": "msg_1", "type": "message", "role": "assistant", "status": "completed",
		"content": []map[string]interface{}{{"type": "output_text", "text": "Use a simple blue compass.", "annotations": []interface{}{}}},
	}}, "", nil)))
	model, _ := p.LanguageModel("arrow-2")
	res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:          quiverPrompt("Create an icon."),
		ProviderOptions: map[string]interface{}{"quiverai": map[string]interface{}{"reasoningEffort": "high", "reasoningSummary": "auto"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("content = %+v", res.Content)
	}
	text, ok := res.Content[0].(types.TextContent)
	if !ok || text.Text != "Use a simple blue compass." || string(text.ProviderMetadata) != `{"quiverai":{"itemId":"msg_1"}}` {
		t.Fatalf("content[0] = %#v", res.Content[0])
	}
	if res.FinishReason != types.FinishReasonStop {
		t.Fatalf("finish = %q", res.FinishReason)
	}
	tslmUsageOK(t, &res.Usage)
	wantBody := map[string]interface{}{
		"model":     "arrow-2",
		"input":     []interface{}{map[string]interface{}{"type": "message", "role": "user", "content": []interface{}{map[string]interface{}{"type": "input_text", "text": "Create an icon."}}}},
		"reasoning": map[string]interface{}{"effort": "high", "summary": "auto"},
	}
	if c.path != "/responses" || c.header.Get("Authorization") != "Bearer test-api-key" || c.header.Get("Content-Type") != "application/json" || !reflect.DeepEqual(c.body, wantBody) {
		t.Fatalf("path = %q header = %v body = %v", c.path, c.header, c.body)
	}
	tslmUserAgentOnce(t, c.header)
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > replays opaque reasoning ids without private or encrypted reasoning in %s
func TestTSPortLanguageModelReplaysOpaqueReasoning(t *testing.T) {
	for _, method := range []string{"DoGenerate", "DoStream"} {
		t.Run(method, func(t *testing.T) {
			handler := tslmJSON(tslmResponse(nil, "", nil))
			if method == "DoStream" {
				handler = func(w http.ResponseWriter) {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("data: [DONE]\n\n"))
				}
			}
			p, c := tslmServer(t, handler)
			model, _ := p.LanguageModel("arrow-2")
			prompt := types.Prompt{Messages: []types.Message{
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ReasoningContent{Text: "private reasoning", ProviderOptions: map[string]interface{}{"quiverai": map[string]interface{}{
						"itemId":                    "rs_opaque",
						"reasoningSummary":          []interface{}{map[string]interface{}{"type": "summary_text", "text": "safe summary"}},
						"reasoningContent":          []interface{}{map[string]interface{}{"type": "reasoning_text", "text": "private reasoning"}},
						"reasoningEncryptedContent": "encrypted",
					}}},
					types.ToolCallContent{ToolCallID: "call_1", ToolName: "write_file", Input: `{"path":"icon.svg"}`, ProviderOptions: map[string]interface{}{"quiverai": map[string]interface{}{"itemId": "fc_1"}}},
				}},
				{Role: types.RoleTool, Content: []types.ContentPart{
					types.ToolResultContent{ToolCallID: "call_1", ToolName: "write_file", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"staged": true}}},
				}},
			}}
			if method == "DoGenerate" {
				if _, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt}); err != nil {
					t.Fatal(err)
				}
			} else {
				stream, err := model.DoStream(context.Background(), &provider.GenerateOptions{Prompt: prompt})
				if err != nil {
					t.Fatal(err)
				}
				drainStream(t, stream)
			}
			want := []interface{}{
				map[string]interface{}{"type": "reasoning", "id": "rs_opaque", "summary": []interface{}{map[string]interface{}{"type": "summary_text", "text": "safe summary"}}},
				map[string]interface{}{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "write_file", "arguments": `{"path":"icon.svg"}`},
				map[string]interface{}{"type": "function_call_output", "call_id": "call_1", "output": `{"staged":true}`},
			}
			if !reflect.DeepEqual(c.body["input"], want) {
				t.Fatalf("input = %#v", c.body["input"])
			}
		})
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > preserves retry metadata for streamed %s events
func TestTSPortLanguageModelStreamedFailureThroughStreamText(t *testing.T) {
	for _, typ := range []string{"response.failed", "error"} {
		t.Run(typ, func(t *testing.T) {
			respErr := map[string]interface{}{"code": "service_unavailable", "message": "Try again later.", "status_code": 503}
			event := map[string]interface{}{"type": typ, "sequence_number": 0, "error": respErr}
			if typ == "response.failed" {
				event = map[string]interface{}{"type": typ, "sequence_number": 0, "response": tslmResponse(nil, "failed", map[string]interface{}{"error": respErr})}
			}
			p, _ := tslmServer(t, tslmSSE(event))
			model, _ := p.LanguageModel("arrow-2")
			zero := 0
			res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "Create an icon.", MaxRetries: &zero})
			if err != nil {
				t.Fatal(err)
			}
			var failure error
			for chunk := range res.Chunks() {
				if chunk.Type == provider.ChunkTypeError && failure == nil {
					failure = chunk.Err
				}
			}
			var se *providererrors.StreamProviderError
			if !errors.As(failure, &se) || se.StatusCode == nil || *se.StatusCode != 503 || !se.IsRetryable {
				t.Fatalf("failure = %#v", failure)
			}
		})
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > validates native reasoning and maps unsupported top-level reasoning in %s
func TestTSPortLanguageModelNativeReasoningAndNone(t *testing.T) {
	for _, method := range []string{"DoGenerate", "DoStream"} {
		t.Run(method, func(t *testing.T) {
			handler := tslmJSON(tslmResponse(nil, "", nil))
			if method == "DoStream" {
				handler = func(w http.ResponseWriter) {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("data: [DONE]\n\n"))
				}
			}
			p, c := tslmServer(t, handler)
			model, _ := p.LanguageModel("arrow-2")
			call := func(opts *provider.GenerateOptions) ([]types.Warning, error) {
				if method == "DoGenerate" {
					r, err := model.DoGenerate(context.Background(), opts)
					if err != nil {
						return nil, err
					}
					return r.Warnings, nil
				}
				s, err := model.DoStream(context.Background(), opts)
				if err != nil {
					return nil, err
				}
				for _, ch := range drainStream(t, s) {
					if ch.Type == provider.ChunkTypeStreamStart {
						return ch.Warnings, nil
					}
				}
				return nil, nil
			}
			for _, q := range []map[string]interface{}{{"reasoningEffort": "none"}, {"reasoningSummary": "detailed"}} {
				_, err := call(&provider.GenerateOptions{Prompt: quiverPrompt("Create an icon."), ProviderOptions: map[string]interface{}{"quiverai": q}})
				if !providererrors.IsInvalidArgumentError(err) {
					t.Fatalf("%v: err = %v, want InvalidArgumentError", q, err)
				}
			}
			warnings, err := call(&provider.GenerateOptions{Prompt: quiverPrompt("Create an icon."), Reasoning: reasoningPtr(types.ReasoningNone)})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, w := range warnings {
				if w.Type == "compatibility" && w.Feature == "reasoning" && w.Details == `reasoning "none" is not directly supported by this model. mapped to effort "low".` {
					found = true
				}
			}
			reasoning, _ := c.body["reasoning"].(map[string]interface{})
			if !found || reasoning["effort"] != "low" {
				t.Fatalf("warnings = %+v, reasoning = %v", warnings, c.body["reasoning"])
			}
		})
	}
}

func tslmItemID(t *testing.T, md map[string]interface{}, want string) {
	t.Helper()
	inner, _ := md["quiverai"].(map[string]interface{})
	if len(md) != 1 || len(inner) != 1 || inner["itemId"] != want {
		t.Fatalf("providerMetadata = %#v, want quiverai.itemId %q", md, want)
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > streams complete function calls and terminal usage
func TestTSPortLanguageModelStreamsFunctionCallsUsage(t *testing.T) {
	completed := tslmResponse([]map[string]interface{}{{"id": "fc_1", "type": "function_call", "status": "completed", "call_id": "call_1", "name": "write_file", "arguments": `{"path":"icon.svg"}`}}, "", nil)
	p, _ := tslmServer(t, tslmSSE(
		map[string]interface{}{"type": "response.output_item.added", "sequence_number": 0, "output_index": 0, "item": map[string]interface{}{"id": "fc_1", "type": "function_call", "status": "in_progress", "call_id": "call_1", "name": "write_file", "arguments": ""}},
		map[string]interface{}{"type": "response.function_call_arguments.delta", "sequence_number": 1, "item_id": "fc_1", "output_index": 0, "call_id": "call_1", "delta": `{"path":`},
		map[string]interface{}{"type": "response.function_call_arguments.done", "sequence_number": 2, "item_id": "fc_1", "output_index": 0, "call_id": "call_1", "arguments": `{"path":"icon.svg"}`},
		map[string]interface{}{"type": "response.output_item.done", "sequence_number": 3, "output_index": 0, "item": completed["output"].([]map[string]interface{})[0]},
		map[string]interface{}{"type": "response.completed", "sequence_number": 4, "response": completed},
	))
	model, _ := p.LanguageModel("arrow-2-telos")
	stream, err := model.DoStream(context.Background(), &provider.GenerateOptions{Prompt: quiverPrompt("Create an icon.")})
	if err != nil {
		t.Fatal(err)
	}
	chunks := drainStream(t, stream)
	var call *types.ToolCall
	for i := range chunks {
		if chunks[i].Type == provider.ChunkTypeToolCall {
			call = chunks[i].ToolCall
		}
	}
	if call == nil || call.ID != "call_1" || call.ToolName != "write_file" || call.RawArguments != `{"path":"icon.svg"}` {
		t.Fatalf("tool call = %+v", call)
	}
	tslmItemID(t, call.ProviderMetadata, "fc_1")
	last := chunks[len(chunks)-1]
	if last.Type != provider.ChunkTypeFinish || last.FinishReason != types.FinishReasonToolCalls || len(last.ProviderMetadata) != 0 {
		t.Fatalf("last chunk = %+v", last)
	}
	tslmUsageOK(t, last.Usage)
	gotRaw, _ := json.Marshal(last.Usage.Raw)
	wantRaw, _ := json.Marshal(tslmUsage())
	if string(gotRaw) != string(wantRaw) {
		t.Fatalf("usage.raw = %s, want %s", gotRaw, wantRaw)
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > streams complete custom tool calls before execution
func TestTSPortLanguageModelStreamsCustomToolCallsFinish(t *testing.T) {
	completed := tslmResponse([]map[string]interface{}{{"id": "ct_1", "type": "custom_tool_call", "status": "completed", "call_id": "call_custom_1", "name": "write_svg", "input": "<svg />"}}, "", nil)
	p, _ := tslmServer(t, tslmSSE(
		map[string]interface{}{"type": "response.output_item.added", "sequence_number": 0, "output_index": 0, "item": map[string]interface{}{"id": "ct_1", "type": "custom_tool_call", "status": "in_progress", "call_id": "call_custom_1", "name": "write_svg", "input": ""}},
		map[string]interface{}{"type": "response.custom_tool_call_input.delta", "sequence_number": 1, "item_id": "ct_1", "output_index": 0, "delta": "<svg"},
		map[string]interface{}{"type": "response.custom_tool_call_input.delta", "sequence_number": 2, "item_id": "ct_1", "output_index": 0, "delta": " />"},
		map[string]interface{}{"type": "response.output_item.done", "sequence_number": 3, "output_index": 0, "item": completed["output"].([]map[string]interface{})[0]},
		map[string]interface{}{"type": "response.completed", "sequence_number": 4, "response": completed},
	))
	model, _ := p.LanguageModel("arrow-2")
	stream, err := model.DoStream(context.Background(), &provider.GenerateOptions{Prompt: quiverPrompt("Create an icon.")})
	if err != nil {
		t.Fatal(err)
	}
	chunks := drainStream(t, stream)
	var call *types.ToolCall
	var deltas []string
	for i := range chunks {
		switch chunks[i].Type {
		case provider.ChunkTypeToolCall:
			call = chunks[i].ToolCall
		case provider.ChunkTypeToolInputDelta:
			deltas = append(deltas, chunks[i].Text)
		}
	}
	if call == nil || call.ID != "call_custom_1" || call.ToolName != "write_svg" {
		t.Fatalf("tool call = %+v", call)
	}
	assertRawArgumentsDecodeTo(t, call.RawArguments, "<svg />")
	tslmItemID(t, call.ProviderMetadata, "ct_1")
	if !reflect.DeepEqual(deltas, []string{"<svg", " />"}) {
		t.Fatalf("input deltas = %q", deltas)
	}
	if last := chunks[len(chunks)-1]; last.Type != provider.ChunkTypeFinish || last.FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("last chunk = %+v", last)
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > supports caller-executed custom tools
func TestTSPortLanguageModelCustomToolMetadata(t *testing.T) {
	p, c := tslmServer(t, tslmJSON(tslmResponse([]map[string]interface{}{{"id": "ct_1", "type": "custom_tool_call", "status": "completed", "call_id": "call_custom_1", "name": "write_svg", "input": "<svg />"}}, "", nil)))
	model, _ := p.LanguageModel("arrow-2")
	res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: quiverPrompt("Create an icon."),
		Tools: []types.Tool{{Type: "provider", ProviderID: "quiverai.custom", Name: "write_svg", ProviderArgs: map[string]interface{}{
			"description": "Return SVG source.", "format": map[string]interface{}{"type": "text"},
		}}},
		ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "write_svg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantTools := []interface{}{map[string]interface{}{"type": "custom", "name": "write_svg", "description": "Return SVG source.", "format": map[string]interface{}{"type": "text"}}}
	if !reflect.DeepEqual(c.body["tools"], wantTools) || !reflect.DeepEqual(c.body["tool_choice"], map[string]interface{}{"type": "custom", "name": "write_svg"}) {
		t.Fatalf("tools = %v, tool_choice = %v", c.body["tools"], c.body["tool_choice"])
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "call_custom_1" || res.ToolCalls[0].ToolName != "write_svg" {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}
	assertRawArgumentsDecodeTo(t, res.ToolCalls[0].RawArguments, "<svg />")
	tslmItemID(t, res.ToolCalls[0].ProviderMetadata, "ct_1")
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > creates language models and throws for unsupported embedding models
func TestTSPortProviderLanguageModelsAndEmbeddings(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	m, err := p.LanguageModel("arrow-2")
	if err != nil || m.ModelID() != "arrow-2" {
		t.Fatalf("LanguageModel = %v, %v", m, err)
	}
	lm, err := p.LanguageModel("arrow-2-telos")
	if err != nil || lm.Provider() != "quiverai.responses" {
		t.Fatalf("LanguageModel = %v, %v", lm, err)
	}
	var nsm *providererrors.NoSuchModelError
	if e, err := p.EmbeddingModel("embed-model"); e != nil || !errors.As(err, &nsm) {
		t.Fatalf("EmbeddingModel = %v, %v", e, err)
	}
	// Go has no deprecated textEmbeddingModel alias; EmbeddingModel is the only entry point.
}

// tslmRestore serialises and restores a model like TS roundTripModel.
func tslmRestore(t *testing.T, p *Provider, modelID string) provider.LanguageModel {
	t.Helper()
	model, err := p.LanguageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := provider.SerializeModel(model)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := provider.DeserializeModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	return restored
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > workflow serialization > restores QuiverAI HTTP error handling
func TestTSPortLanguageModelWorkflowRestoresHTTPErrors(t *testing.T) {
	t.Setenv("QUIVERAI_API_KEY", "test-api-key")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": 503, "code": "service_unavailable", "message": "Model capacity is temporarily unavailable.", "request_id": "req_1"})
	}))
	defer srv.Close()
	model := tslmRestore(t, New(Config{BaseURL: srv.URL}), "arrow-2")
	_, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: quiverPrompt("Create an icon.")})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) || pe.Message != "Model capacity is temporarily unavailable." || pe.StatusCode != 503 || !pe.IsRetryable() {
		t.Fatalf("err = %#v", err)
	}
}

// TS: packages/quiverai/src/quiverai-language-model.test.ts :: QuiverAI language model > workflow serialization > restores QuiverAI response error metadata in %s
func TestTSPortLanguageModelWorkflowRestoresResponseErrors(t *testing.T) {
	t.Setenv("QUIVERAI_API_KEY", "test-api-key")
	for _, method := range []string{"DoGenerate", "DoStream"} {
		t.Run(method, func(t *testing.T) {
			respErr := map[string]interface{}{"code": "service_unavailable", "message": "Try again later.", "status_code": 503}
			failed := tslmResponse(nil, "failed", map[string]interface{}{"error": respErr})
			handler := tslmJSON(failed)
			if method == "DoStream" {
				handler = tslmSSE(map[string]interface{}{"type": "response.failed", "sequence_number": 0, "response": failed})
			}
			p, _ := tslmServer(t, handler)
			model := tslmRestore(t, p, "arrow-2")
			opts := &provider.GenerateOptions{Prompt: quiverPrompt("Create an icon.")}
			if method == "DoGenerate" {
				_, err := model.DoGenerate(context.Background(), opts)
				var pe *providererrors.ProviderError
				if !errors.As(err, &pe) || pe.Message != "Try again later." || pe.StatusCode != 503 || !pe.IsRetryable() {
					t.Fatalf("err = %#v", err)
				}
				return
			}
			zero := 0
			res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "Create an icon.", MaxRetries: &zero})
			if err != nil {
				t.Fatal(err)
			}
			var failure error
			for chunk := range res.Chunks() {
				if chunk.Type == provider.ChunkTypeError && failure == nil {
					failure = chunk.Err
				}
			}
			var se *providererrors.StreamProviderError
			if !errors.As(failure, &se) || se.StatusCode == nil || *se.StatusCode != 503 || !se.IsRetryable || !strings.Contains(failure.Error(), "Try again later.") {
				t.Fatalf("failure = %#v", failure)
			}
		})
	}
}
