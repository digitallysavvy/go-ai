package openresponses

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tplmServer records the JSON request bodies and answers each request with
// respond.
type tplmServer struct {
	mu     sync.Mutex
	bodies []map[string]interface{}
}

func (s *tplmServer) body(t *testing.T, i int) map[string]interface{} {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i < 0 {
		i += len(s.bodies)
	}
	if i < 0 || i >= len(s.bodies) {
		t.Fatalf("no request %d (have %d)", i, len(s.bodies))
	}
	return s.bodies[i]
}

func tplmStart(t *testing.T, contentType, body string) (*tplmServer, string) {
	t.Helper()
	s := &tplmServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]interface{}
		_ = json.Unmarshal(raw, &parsed)
		s.mu.Lock()
		s.bodies = append(s.bodies, parsed)
		s.mu.Unlock()
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return s, srv.URL + "/v1"
}

func tplmOutputBody(t *testing.T, output ...interface{}) string {
	t.Helper()
	b, err := json.Marshal(map[string]interface{}{
		"id": "resp_1", "object": "response", "created_at": 0, "model": "test-model", "status": "completed",
		"output": output, "usage": map[string]interface{}{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const tplmMessageOutput = `{"id":"msg_1","object":"response","created_at":0,"model":"gemma-7b-it","status":"completed","output":[{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"ok","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

func tplmModel(t *testing.T, baseURL string, exts ...Extension) provider.LanguageModel {
	t.Helper()
	m, err := New(Config{BaseURL: baseURL, Name: "lmstudio", Extensions: exts}).LanguageModel("gemma-7b-it")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func tplmJSON(t *testing.T, v interface{}) interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func tplmParse(t *testing.T, s string) interface{} {
	t.Helper()
	var out interface{}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func tplmDocSearchExt(providerExecuted bool) Extension {
	return Extension{
		ID:         "acme.document_search",
		ToolType:   "acme:document_search",
		ItemTypes:  []string{"acme:document_search_call", "acme:document_search_result", "acme:document_search_receipt"},
		EventTypes: []string{"acme:document_search_input"},
		EncodeTool: func(name string, args map[string]interface{}) (map[string]interface{}, error) {
			out := map[string]interface{}{"name": name}
			for k, v := range args {
				out[k] = v
			}
			return out, nil
		},
		EncodeToolChoice: func(name string, _ map[string]interface{}) (map[string]interface{}, error) {
			return map[string]interface{}{"name": name}, nil
		},
		DecodeItem:      tplmDecodeItem(providerExecuted),
		EncodeInputItem: tplmEncodeInput("acme:document_search_call", "acme:document_search_result", "query", "result"),
		DecodeEvent:     tplmDecodeEvent(providerExecuted),
	}
}

func tplmBareDocSearchExt() Extension {
	e := tplmDocSearchExt(true)
	e.ToolType, e.ItemTypes, e.EventTypes = "", nil, nil
	e.AllowBareTypes = true
	e.BareToolType = "web_search"
	e.BareItemTypes = []string{"web_search_call", "custom_tool_call", "custom_tool_call_output"}
	e.BareEventTypes = []string{"response.custom_tool_call_input.delta"}
	e.EncodeInputItem = tplmEncodeInput("custom_tool_call", "custom_tool_call_output", "input", "output")
	return e
}

func tplmDecodeItem(providerExecuted bool) func(ExtensionItem, string) ([]types.ContentPart, error) {
	return func(item ExtensionItem, _ string) ([]types.ContentPart, error) {
		id, _ := item["call_id"].(string)
		name, _ := item["name"].(string)
		pe := providerExecuted
		if b, ok := item["provider_executed"].(bool); ok {
			pe = b
		}
		input, _ := json.Marshal(item["query"])
		call := types.ToolCallContent{ToolCallID: id, ToolName: name, Input: string(input), ProviderExecuted: pe}
		result := types.ToolResultContent{ToolCallID: id, ToolName: name, Result: item["result"]}
		switch item.Type() {
		case "acme:document_search_call", "web_search_call":
			if item.Type() == "acme:document_search_call" || item["result"] == nil {
				return []types.ContentPart{call}, nil
			}
			return []types.ContentPart{call, result}, nil
		case "acme:document_search_result":
			return []types.ContentPart{result}, nil
		}
		return []types.ContentPart{call, result}, nil
	}
}

func tplmEncodeInput(callType, resultType, callField, resultField string) func(types.ContentPart, types.Tool) ([]ExtensionItem, error) {
	return func(part types.ContentPart, _ types.Tool) ([]ExtensionItem, error) {
		switch p := part.(type) {
		case types.ToolCallContent:
			return []ExtensionItem{{"type": callType, "id": "call_item_" + p.ToolCallID, "status": "completed", "call_id": p.ToolCallID, "name": p.ToolName, callField: tplmCallInput(p)}}, nil
		case types.ToolResultContent:
			return []ExtensionItem{{"type": resultType, "id": "result_item_" + p.ToolCallID, "status": "completed", "call_id": p.ToolCallID, "name": p.ToolName, resultField: p.Output}}, nil
		}
		return nil, nil
	}
}

func tplmCallInput(p types.ToolCallContent) interface{} {
	if p.Arguments != nil {
		return p.Arguments
	}
	var v interface{}
	if json.Unmarshal([]byte(p.Input), &v) == nil {
		return v
	}
	return p.Input
}

func tplmDecodeEvent(providerExecuted bool) func(ExtensionEvent, map[string]interface{}) ([]*provider.StreamChunk, error) {
	return func(event ExtensionEvent, _ map[string]interface{}) ([]*provider.StreamChunk, error) {
		id, _ := event["call_id"].(string)
		name, _ := event["name"].(string)
		delta, _ := event["delta"].(string)
		return []*provider.StreamChunk{
			{Type: provider.ChunkTypeToolInputStart, ID: id, ToolCall: &types.ToolCall{ID: id, ToolName: name, ProviderExecuted: providerExecuted, ProviderExecutedSet: true}},
			{Type: provider.ChunkTypeToolInputDelta, ID: id, Text: delta},
			{Type: provider.ChunkTypeToolInputEnd, ID: id},
		}, nil
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > should reject workflow serialization when extension codecs are registered
func TestTSPortOpenResponsesRejectsWorkflowSerializationWithExtensions(t *testing.T) {
	m := tplmModel(t, "http://127.0.0.1:1/v1", tplmDocSearchExt(true))
	s, ok := m.(provider.SerializableModelStrict)
	if !ok {
		t.Fatalf("%T is not SerializableModelStrict", m)
	}
	_, err := s.SerializeStrict()
	if err == nil || !strings.Contains(err.Error(), "Open Responses models with registered extensions cannot be serialized across workflow boundaries.") {
		t.Fatalf("err = %v", err)
	}
}

func tplmRequestInput(t *testing.T, s *tplmServer, i int) interface{} {
	t.Helper()
	return s.body(t, i)["input"]
}

func tplmMeta(t *testing.T, raw json.RawMessage) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("metadata %q: %v", raw, err)
	}
	return v
}

func tplmExtMeta(id string, ref map[string]interface{}) interface{} {
	m := map[string]interface{}{"id": id}
	for k, v := range ref {
		m[k] = v
	}
	return map[string]interface{}{"lmstudio": map[string]interface{}{"openResponsesExtension": m}}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > manual history replay > should decode and losslessly replay a registered hosted-tool receipt
func TestTSPortOpenResponsesReplaysRegisteredReceipt(t *testing.T) {
	receipt := map[string]interface{}{
		"id": "search_1", "type": "acme:document_search_receipt", "status": "completed", "call_id": "call_1", "name": "documentSearch",
		"provider_executed": false, "query": map[string]interface{}{"text": "climate"},
		"result":         map[string]interface{}{"documents": []interface{}{map[string]interface{}{"id": "doc_1", "score": 0.9}}},
		"opaque_receipt": map[string]interface{}{"trace_id": "trace_1", "implementation_version": 3},
	}
	srv, base := tplmStart(t, "application/json", tplmOutputBody(t, receipt))
	m := tplmModel(t, base, tplmDocSearchExt(true))
	first, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Content) != 3 {
		t.Fatalf("content = %#v", first.Content)
	}
	carrier, ok := first.Content[0].(types.CustomContent)
	if !ok || carrier.Kind != "open-responses.extension-replay" ||
		!reflect.DeepEqual(tplmMeta(t, carrier.ProviderMetadata), tplmExtMeta("acme.document_search", map[string]interface{}{"item": tplmJSON(t, receipt)})) {
		t.Fatalf("carrier = %#v", first.Content[0])
	}
	ref := tplmExtMeta("acme.document_search", map[string]interface{}{"itemId": "search_1"})
	call, ok := first.Content[1].(types.ToolCallContent)
	if !ok || call.ToolCallID != "call_1" || call.ToolName != "documentSearch" || call.Input != `{"text":"climate"}` || call.ProviderExecuted ||
		!reflect.DeepEqual(tplmMeta(t, call.ProviderMetadata), ref) {
		t.Fatalf("tool call = %#v", first.Content[1])
	}
	res, ok := first.Content[2].(types.ToolResultContent)
	if !ok || res.ToolCallID != "call_1" || res.ToolName != "documentSearch" ||
		!reflect.DeepEqual(tplmJSON(t, res.Result), receipt["result"]) || !reflect.DeepEqual(tplmMeta(t, res.ProviderMetadata), ref) {
		t.Fatalf("tool result = %#v", first.Content[2])
	}

	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleAssistant, Content: first.Content},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := tplmRequestInput(t, srv, 1); !reflect.DeepEqual(got, []interface{}{tplmJSON(t, receipt)}) {
		t.Fatalf("replayed input = %v", got)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > manual history replay > should decode and losslessly replay an explicitly registered bare item
func TestTSPortOpenResponsesReplaysBareItem(t *testing.T) {
	receipt := map[string]interface{}{
		"id": "search_1", "type": "web_search_call", "status": "completed", "call_id": "call_1", "name": "documentSearch",
		"query": map[string]interface{}{"text": "climate"}, "result": map[string]interface{}{"documents": []interface{}{"doc_1"}},
		"opaque_receipt": map[string]interface{}{"trace_id": "trace_1"},
	}
	srv, base := tplmStart(t, "application/json", tplmOutputBody(t, map[string]interface{}{"id": "unknown_1", "type": "unregistered_call", "status": "completed"}, receipt))
	m := tplmModel(t, base, tplmBareDocSearchExt())
	first, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, p := range first.Content {
		if c, ok := p.(types.ToolCallContent); ok && c.ToolCallID == "call_1" && c.ToolName == "documentSearch" && c.Input == `{"text":"climate"}` && c.ProviderExecuted &&
			reflect.DeepEqual(tplmMeta(t, c.ProviderMetadata), tplmExtMeta("acme.document_search", map[string]interface{}{"itemId": "search_1"})) {
			found = true
		}
	}
	if !found {
		t.Fatalf("content = %#v", first.Content)
	}
	carrier, ok := first.Content[0].(types.CustomContent)
	if !ok || carrier.Kind != "open-responses.extension-replay" {
		t.Fatalf("content[0] = %#v, want the replay carrier", first.Content[0])
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{carrier}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if got := tplmRequestInput(t, srv, 1); !reflect.DeepEqual(got, []interface{}{tplmJSON(t, receipt)}) {
		t.Fatalf("replayed input = %v", got)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > manual history replay > should replay a source-only extension item through response history
func TestTSPortOpenResponsesReplaysSourceOnlyItem(t *testing.T) {
	source := map[string]interface{}{
		"id": "source_1", "type": "acme:document_search_receipt", "status": "completed", "url": "https://example.com/documentation",
		"title": "Extension documentation", "opaque_receipt": map[string]interface{}{"trace_id": "trace_source_1"},
	}
	srv, base := tplmStart(t, "application/json", tplmOutputBody(t, source))
	ext := tplmDocSearchExt(true)
	ext.DecodeItem = func(item ExtensionItem, _ string) ([]types.ContentPart, error) {
		url, _ := item["url"].(string)
		title, _ := item["title"].(string)
		return []types.ContentPart{types.SourceContent{SourceType: "url", ID: item.ID(), URL: url, Title: title}}, nil
	}
	m := tplmModel(t, base, ext)
	first, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Content) != 2 {
		t.Fatalf("content = %#v", first.Content)
	}
	carrier, ok := first.Content[0].(types.CustomContent)
	if !ok || !reflect.DeepEqual(tplmMeta(t, carrier.ProviderMetadata), tplmExtMeta("acme.document_search", map[string]interface{}{"item": tplmJSON(t, source)})) {
		t.Fatalf("carrier = %#v", first.Content[0])
	}
	src, ok := first.Content[1].(types.SourceContent)
	if !ok || src.ID != "source_1" || src.URL != "https://example.com/documentation" || src.Title != "Extension documentation" || src.SourceType != "url" ||
		!reflect.DeepEqual(tplmMeta(t, src.ProviderMetadata), tplmExtMeta("acme.document_search", map[string]interface{}{"itemId": "source_1"})) {
		t.Fatalf("source = %#v", first.Content[1])
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{carrier}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if got := tplmRequestInput(t, srv, 1); !reflect.DeepEqual(got, []interface{}{tplmJSON(t, source)}) {
		t.Fatalf("replayed input = %v", got)
	}
}

func tplmClientHistory(t *testing.T, ext Extension, want string) {
	t.Helper()
	srv, base := tplmStart(t, "application/json", tplmMessageOutput)
	m := tplmModel(t, base, ext)
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_client", ToolName: "documentSearch", Input: `{"text":"weather"}`}}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call_client", ToolName: "documentSearch",
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"documents": []interface{}{"forecast"}}}}}},
		}},
		Tools: []types.Tool{{Name: "documentSearch", Type: "provider", ProviderID: "acme.document_search", ProviderArgs: map[string]interface{}{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := tplmRequestInput(t, srv, 0); !reflect.DeepEqual(got, tplmParse(t, want)) {
		t.Fatalf("input = %v", got)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > manual history replay > should encode bare extension history when original wire metadata is unavailable
func TestTSPortOpenResponsesEncodesBareHistoryWithoutMetadata(t *testing.T) {
	tplmClientHistory(t, tplmBareDocSearchExt(), `[
	  {"type":"custom_tool_call","id":"call_item_call_client","status":"completed","call_id":"call_client","name":"documentSearch","input":{"text":"weather"}},
	  {"type":"custom_tool_call_output","id":"result_item_call_client","status":"completed","call_id":"call_client","name":"documentSearch","output":{"type":"json","value":{"documents":["forecast"]}}}]`)
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > manual history replay > should encode client-executed extension calls and results without original wire metadata
func TestTSPortOpenResponsesEncodesClientExtensionHistory(t *testing.T) {
	tplmClientHistory(t, tplmDocSearchExt(false), `[
	  {"type":"acme:document_search_call","id":"call_item_call_client","status":"completed","call_id":"call_client","name":"documentSearch","query":{"text":"weather"}},
	  {"type":"acme:document_search_result","id":"result_item_call_client","status":"completed","call_id":"call_client","name":"documentSearch","result":{"type":"json","value":{"documents":["forecast"]}}}]`)
}

func tplmGenerate(t *testing.T, ext []Extension, opts *provider.GenerateOptions) (*tplmServer, *types.GenerateResult) {
	t.Helper()
	srv, base := tplmStart(t, "application/json", tplmMessageOutput)
	res, err := tplmModel(t, base, ext...).DoGenerate(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return srv, res
}

func tplmWeatherTools() []types.Tool {
	strict := true
	return []types.Tool{
		{Name: "get_weather", Description: "Get the current weather for a location", Parameters: tplmParseNoT(`{"type":"object","properties":{"location":{"type":"string","description":"The city and state"}},"required":["location"]}`)},
		{Name: "search", Description: "Search for information", Strict: &strict, Parameters: tplmParseNoT(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`)},
		{Name: "web_search", Type: "provider", ProviderID: "openai.web_search", ProviderArgs: map[string]interface{}{}},
		{Name: "file_search", Type: "provider", ProviderID: "openai.file_search", ProviderArgs: map[string]interface{}{"vectorStoreIds": []interface{}{"vs_123"}}},
	}
}

func tplmParseNoT(s string) interface{} {
	var out interface{}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		panic(err)
	}
	return out
}

func tplmWarnings(res *types.GenerateResult) [][2]string {
	var out [][2]string
	for _, w := range res.Warnings {
		out = append(out, [2]string{w.Type, w.Feature})
	}
	return out
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > tools > should send correct request body with tools
func TestTSPortOpenResponsesSendsToolsRequestBody(t *testing.T) {
	srv, _ := tplmGenerate(t, nil, &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}, Tools: tplmWeatherTools()})
	want := tplmParse(t, `{"model":"gemma-7b-it","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Hello"}]}],"tools":[
	  {"type":"function","name":"get_weather","description":"Get the current weather for a location","parameters":{"type":"object","properties":{"location":{"type":"string","description":"The city and state"}},"required":["location"]}},
	  {"type":"function","name":"search","description":"Search for information","parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]},"strict":true}]}`)
	if got := srv.body(t, 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("body = %v", got)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > tools > should warn for each unsupported provider-defined tool
func TestTSPortOpenResponsesWarnsForEachUnsupportedProviderTool(t *testing.T) {
	_, res := tplmGenerate(t, nil, &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}, Tools: tplmWeatherTools()})
	want := [][2]string{{"unsupported", "provider-defined tool openai.web_search"}, {"unsupported", "provider-defined tool openai.file_search"}}
	if got := tplmWarnings(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("warnings = %v", got)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > tools > should encode registered provider tools and preserve warnings for unregistered tools
func TestTSPortOpenResponsesEncodesRegisteredProviderTools(t *testing.T) {
	srv, res := tplmGenerate(t, []Extension{tplmDocSearchExt(true)}, &provider.GenerateOptions{
		Prompt: types.Prompt{Text: "Hello"},
		Tools: []types.Tool{
			{Name: "lookup", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
			{Name: "documentSearch", Type: "provider", ProviderID: "acme.document_search", ProviderArgs: map[string]interface{}{"index": "docs"}},
			{Name: "unregistered", Type: "provider", ProviderID: "acme.unregistered", ProviderArgs: map[string]interface{}{}},
		},
		ToolChoice: types.ToolChoice{Type: "tool", ToolName: "documentSearch"},
	})
	body := srv.body(t, 0)
	wantTools := tplmParse(t, `[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{}}},{"type":"acme:document_search","name":"documentSearch","index":"docs"}]`)
	if !reflect.DeepEqual(body["tools"], wantTools) {
		t.Fatalf("tools = %v", body["tools"])
	}
	if !reflect.DeepEqual(body["tool_choice"], tplmParse(t, `{"type":"acme:document_search","name":"documentSearch"}`)) {
		t.Fatalf("tool_choice = %v", body["tool_choice"])
	}
	if got := tplmWarnings(res); !reflect.DeepEqual(got, [][2]string{{"unsupported", "provider-defined tool acme.unregistered"}}) {
		t.Fatalf("warnings = %v", got)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > tools > should encode explicitly registered bare provider tools and tool choices
func TestTSPortOpenResponsesEncodesBareProviderTools(t *testing.T) {
	srv, res := tplmGenerate(t, []Extension{tplmBareDocSearchExt()}, &provider.GenerateOptions{
		Prompt:     types.Prompt{Text: "Hello"},
		Tools:      []types.Tool{{Name: "documentSearch", Type: "provider", ProviderID: "acme.document_search", ProviderArgs: map[string]interface{}{"index": "docs"}}},
		ToolChoice: types.ToolChoice{Type: "tool", ToolName: "documentSearch"},
	})
	body := srv.body(t, 0)
	if !reflect.DeepEqual(body["tools"], tplmParse(t, `[{"type":"web_search","name":"documentSearch","index":"docs"}]`)) ||
		!reflect.DeepEqual(body["tool_choice"], tplmParse(t, `{"type":"web_search","name":"documentSearch"}`)) || len(res.Warnings) != 0 {
		t.Fatalf("body = %v, warnings = %v", body, res.Warnings)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > tools > should warn and omit a registered provider tool and its selected choice when it cannot be encoded
func TestTSPortOpenResponsesOmitsUnencodableProviderTool(t *testing.T) {
	ext := tplmDocSearchExt(true)
	ext.EncodeTool = func(string, map[string]interface{}) (map[string]interface{}, error) { return nil, nil }
	srv, res := tplmGenerate(t, []Extension{ext}, &provider.GenerateOptions{
		Prompt:     types.Prompt{Text: "Hello"},
		Tools:      []types.Tool{{Name: "documentSearch", Type: "provider", ProviderID: "acme.document_search", ProviderArgs: map[string]interface{}{}}},
		ToolChoice: types.ToolChoice{Type: "tool", ToolName: "documentSearch"},
	})
	body := srv.body(t, 0)
	if _, has := body["tools"]; has {
		t.Errorf("tools = %v", body["tools"])
	}
	if _, has := body["tool_choice"]; has {
		t.Errorf("tool_choice = %v", body["tool_choice"])
	}
	if got := tplmWarnings(res); !reflect.DeepEqual(got, [][2]string{{"unsupported", "provider-defined tool acme.document_search"}}) {
		t.Fatalf("warnings = %v", got)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > tools > should omit a selected unregistered provider tool choice
func TestTSPortOpenResponsesOmitsUnregisteredToolChoice(t *testing.T) {
	srv, res := tplmGenerate(t, nil, &provider.GenerateOptions{
		Prompt:     types.Prompt{Text: "Hello"},
		Tools:      []types.Tool{{Name: "unregistered", Type: "provider", ProviderID: "acme.unregistered", ProviderArgs: map[string]interface{}{}}},
		ToolChoice: types.ToolChoice{Type: "tool", ToolName: "unregistered"},
	})
	body := srv.body(t, 0)
	if _, has := body["tools"]; has {
		t.Errorf("tools = %v", body["tools"])
	}
	if _, has := body["tool_choice"]; has {
		t.Errorf("tool_choice = %v", body["tool_choice"])
	}
	if got := tplmWarnings(res); !reflect.DeepEqual(got, [][2]string{{"unsupported", "provider-defined tool acme.unregistered"}}) {
		t.Fatalf("warnings = %v", got)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doGenerate > multi-turn tool conversation > should send correct request body with user, assistant tool-call, and tool result
func TestTSPortOpenResponsesMultiTurnToolRequestBody(t *testing.T) {
	v, _ := jsonorder.Parse([]byte(`{"temperature":22,"condition":"sunny","humidity":65}`))
	srv, _ := tplmGenerate(t, nil, &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather in Tokyo?"}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_weather_123", ToolName: "get_weather", Input: `{"location":"Tokyo"}`}}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call_weather_123", ToolName: "get_weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: v}}}},
		}},
		Tools: []types.Tool{{Name: "get_weather", Description: "Get the current weather for a location",
			Parameters: tplmParse(t, `{"type":"object","properties":{"location":{"type":"string"}},"required":["location"]}`)}},
	})
	want := tplmParse(t, `{"model":"gemma-7b-it","input":[
	  {"type":"message","role":"user","content":[{"type":"input_text","text":"What is the weather in Tokyo?"}]},
	  {"type":"function_call","call_id":"call_weather_123","name":"get_weather","arguments":"{\"location\":\"Tokyo\"}"},
	  {"type":"function_call_output","call_id":"call_weather_123","output":"{\"temperature\":22,\"condition\":\"sunny\",\"humidity\":65}"}],
	  "tools":[{"type":"function","name":"get_weather","description":"Get the current weather for a location","parameters":{"type":"object","properties":{"location":{"type":"string"}},"required":["location"]}}]}`)
	if got := srv.body(t, 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("body = %v", got)
	}
}

func tplmSSE(events ...interface{}) string {
	var b strings.Builder
	for _, e := range events {
		raw, _ := json.Marshal(e)
		b.WriteString("data: " + string(raw) + "\n\n")
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func tplmStream(t *testing.T, ext Extension, body string) []*provider.StreamChunk {
	t.Helper()
	_, base := tplmStart(t, "text/event-stream", body)
	stream, err := tplmModel(t, base, ext).DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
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

func tplmErrorAndFinish(t *testing.T, chunks []*provider.StreamChunk, want error) {
	t.Helper()
	var errs, finishes int
	for _, c := range chunks {
		switch c.Type {
		case provider.ChunkTypeError:
			errs++
			if !errors.Is(c.Err, want) {
				t.Errorf("error chunk = %#v, want %v", c, want)
			}
		case provider.ChunkTypeFinish:
			finishes++
			if c.FinishReason != types.FinishReasonError || c.RawFinishReason != "" {
				t.Errorf("finish = %s / %q", c.FinishReason, c.RawFinishReason)
			}
		}
	}
	if errs != 1 || finishes != 1 {
		t.Fatalf("%d error chunks, %d finish chunks in %d chunks", errs, finishes, len(chunks))
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doStream > preserves extension item decoding errors when the stream ends (%s)
func TestTSPortOpenResponsesPreservesItemDecodeErrorOnStreamEnd(t *testing.T) {
	// The TS rows differ only in throwing versus rejecting a promise; a Go
	// decoder has one way to fail, returning an error.
	failure := errors.New("Extension item decoding failed")
	ext := tplmDocSearchExt(true)
	ext.DecodeItem = func(ExtensionItem, string) ([]types.ContentPart, error) { return nil, failure }
	body := "data: " + `{"type":"response.output_item.done","sequence_number":0,"output_index":0,"item":{"id":"search-1","type":"acme:document_search_receipt","status":"completed","call_id":"call-1","name":"documentSearch"}}` + "\n\n"
	tplmErrorAndFinish(t, tplmStream(t, ext, body), failure)
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doStream > preserves extension errors when the stream ends
func TestTSPortOpenResponsesPreservesEventDecodeErrorOnStreamEnd(t *testing.T) {
	failure := errors.New("Extension failed")
	ext := tplmDocSearchExt(true)
	ext.DecodeEvent = func(ExtensionEvent, map[string]interface{}) ([]*provider.StreamChunk, error) { return nil, failure }
	body := "data: " + `{"type":"acme:document_search_input","sequence_number":0,"call_id":"call-1","name":"documentSearch","delta":"{}"}` + "\n\n"
	tplmErrorAndFinish(t, tplmStream(t, ext, body), failure)
}

func tplmStreamReceipt(t *testing.T, typ string, receipt map[string]interface{}, events ...interface{}) []*provider.StreamChunk {
	t.Helper()
	all := append(events,
		map[string]interface{}{"type": "response.output_item.done", "sequence_number": 1, "output_index": 0, "item": receipt},
		map[string]interface{}{"type": "response.completed", "sequence_number": 2, "response": map[string]interface{}{
			"id": "response_stream_1", "object": "response", "created_at": 0, "status": "completed", "model": "test-model", "output": []interface{}{receipt},
			"usage": map[string]interface{}{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}})
	return tplmStream(t, map[string]Extension{"namespaced": tplmDocSearchExt(true), "bare": tplmBareDocSearchExt()}[typ], tplmSSE(all...))
}

func tplmLast(t *testing.T, chunks []*provider.StreamChunk) *provider.StreamChunk {
	t.Helper()
	if len(chunks) == 0 {
		t.Fatal("no chunks")
	}
	return chunks[len(chunks)-1]
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doStream > should decode registered extension events and completed items
func TestTSPortOpenResponsesDecodesRegisteredExtensionStream(t *testing.T) {
	receipt := map[string]interface{}{
		"id": "search_stream_1", "type": "acme:document_search_receipt", "status": "completed", "call_id": "call_stream_1", "name": "documentSearch",
		"query": map[string]interface{}{"text": "streamed query"}, "result": map[string]interface{}{"documents": []interface{}{"doc_1"}},
		"opaque_receipt": map[string]interface{}{"cursor": "cursor_1"},
	}
	chunks := tplmStreamReceipt(t, "namespaced", receipt, map[string]interface{}{
		"type": "acme:document_search_input", "sequence_number": 0, "call_id": "call_stream_1", "name": "documentSearch", "delta": `{"text":"streamed query"}`})

	var start, delta, carrier, call, result bool
	ref := tplmExtMeta("acme.document_search", map[string]interface{}{"itemId": "search_stream_1"})
	for _, c := range chunks {
		switch c.Type {
		case provider.ChunkTypeToolInputStart:
			start = start || (c.ID == "call_stream_1" && c.ToolCall != nil && c.ToolCall.ToolName == "documentSearch" && c.ToolCall.ProviderExecuted)
		case provider.ChunkTypeToolInputDelta:
			delta = delta || (c.ID == "call_stream_1" && c.Text == `{"text":"streamed query"}`)
		case provider.ChunkTypeCustom:
			carrier = carrier || (c.CustomContent != nil && c.CustomContent.Kind == "open-responses.extension-replay" &&
				reflect.DeepEqual(tplmMeta(t, c.CustomContent.ProviderMetadata), tplmExtMeta("acme.document_search", map[string]interface{}{"item": tplmJSON(t, receipt)})))
		case provider.ChunkTypeToolCall:
			call = call || (c.ToolCall != nil && c.ToolCall.ID == "call_stream_1" && c.ToolCall.ToolName == "documentSearch" && c.ToolCall.RawArguments == `{"text":"streamed query"}` &&
				c.ToolCall.ProviderExecuted && reflect.DeepEqual(tplmJSON(t, c.ToolCall.ProviderMetadata), ref))
		case provider.ChunkTypeToolResult:
			result = result || (c.ToolResult != nil && c.ToolResult.ToolCallID == "call_stream_1" && c.ToolResult.ToolName == "documentSearch" &&
				reflect.DeepEqual(tplmJSON(t, c.ToolResult.Result), receipt["result"]))
		}
	}
	if !start || !delta || !carrier || !call || !result {
		t.Fatalf("start %v delta %v carrier %v call %v result %v in %d chunks", start, delta, carrier, call, result, len(chunks))
	}
	if f := tplmLast(t, chunks); f.Type != provider.ChunkTypeFinish || f.FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("last chunk = %#v", f)
	}
}

// TS: packages/open-responses/src/responses/open-responses-language-model.test.ts :: OpenResponsesLanguageModel > doStream > should decode explicitly registered bare extension events and completed items
func TestTSPortOpenResponsesDecodesBareExtensionStream(t *testing.T) {
	receipt := map[string]interface{}{
		"id": "search_stream_1", "type": "web_search_call", "status": "completed", "call_id": "call_stream_1", "name": "documentSearch",
		"query": map[string]interface{}{"text": "streamed query"}, "result": map[string]interface{}{"documents": []interface{}{"doc_1"}},
	}
	chunks := tplmStreamReceipt(t, "bare", receipt,
		map[string]interface{}{"type": "response.unregistered.delta", "sequence_number": 0, "call_id": "ignored_call", "name": "ignoredTool", "delta": "ignored"},
		map[string]interface{}{"type": "response.custom_tool_call_input.delta", "sequence_number": 1, "call_id": "call_stream_1", "name": "documentSearch", "delta": `{"text":"streamed query"}`})

	var deltas []string
	var call bool
	for _, c := range chunks {
		switch c.Type {
		case provider.ChunkTypeToolInputDelta:
			deltas = append(deltas, c.ID+"|"+c.Text)
		case provider.ChunkTypeToolCall:
			call = call || (c.ToolCall != nil && c.ToolCall.ID == "call_stream_1" && c.ToolCall.ToolName == "documentSearch" && c.ToolCall.RawArguments == `{"text":"streamed query"}` &&
				c.ToolCall.ProviderExecuted && reflect.DeepEqual(tplmJSON(t, c.ToolCall.ProviderMetadata), tplmExtMeta("acme.document_search", map[string]interface{}{"itemId": "search_stream_1"})))
		}
	}
	if !reflect.DeepEqual(deltas, []string{`call_stream_1|{"text":"streamed query"}`}) || !call {
		t.Fatalf("deltas = %v, call = %v", deltas, call)
	}
	if f := tplmLast(t, chunks); f.Type != provider.ChunkTypeFinish || f.FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("last chunk = %#v", f)
	}
}
