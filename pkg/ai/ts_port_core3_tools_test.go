package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of stream-text.test.ts > provider-executed tools and provider-executed
// dynamic tools. Idiom: TS prints dynamic as undefined on provider-executed
// results and tool-call parts; Go's ToolResult.Dynamic is a bool, so a false
// value is removed from the projection of those parts.

// tsp3Parts is r87cstreambParts for provider-executed tool streams: the
// projection reads ids and result metadata from the chunk, where Go keeps them
// on the ToolCall / ToolResult, so those are filled in; a false dynamic and a
// nil input of a tool-result are removed (TS undefined).
func tsp3Parts(parts []provider.StreamChunk) []map[string]interface{} {
	out := []map[string]interface{}{}
	for _, c := range parts {
		m := r87cstreambPart(c)
		if m == nil {
			continue
		}
		switch c.Type {
		case provider.ChunkTypeToolInputStart, provider.ChunkTypeToolInputEnd:
			if c.ID == "" && c.ToolCall != nil {
				m["id"] = c.ToolCall.ID
			}
		case provider.ChunkTypeToolResult:
			if c.ToolResult.ProviderMetadata != nil {
				m["providerMetadata"] = c.ToolResult.ProviderMetadata
			}
			if m["dynamic"] == false {
				delete(m, "dynamic")
			}
			if v := reflect.ValueOf(m["input"]); !v.IsValid() || (v.Kind() == reflect.Map && v.IsNil()) {
				delete(m, "input")
			}
		}
		out = append(out, m)
	}
	return out
}

func tsp3ProviderExecutedRun(t *testing.T) (*StreamTextResult, []provider.StreamChunk) {
	t.Helper()
	steps := r72streamProviderExecutedSteps()
	steps[len(steps)-1].Usage = r87cstreambUsage() // TS testUsage, with its token details
	return tsp3Collect(t, StreamTextOptions{Model: r71streamModel(nil, steps), Prompt: "prompt",
		Tools: []types.Tool{r72streamWebSearch}, StopWhen: []StopCondition{StepCountIs(4)}, Internal: r87cstreambIDs()})
}

const tsp3WebCall1 = `{"input":{"value":"value"},"providerExecuted":true,"toolCallId":"call-1","toolName":"web_search","type":"tool-call"}`
const tsp3WebCall2 = `{"input":{"value":"value"},"providerExecuted":true,"toolCallId":"call-2","toolName":"web_search","type":"tool-call"}`
const tsp3WebResult1 = `{"input":{"value":"value"},"output":"{ \"value\": \"result1\" }","providerExecuted":true,"providerMetadata":{"provider":{"itemId":"result-1"}},"toolCallId":"call-1","toolName":"web_search","type":"tool-result"}`
const tsp3WebError2 = `{"error":"ERROR","input":{"value":"value"},"providerExecuted":true,"providerMetadata":{"provider":{"itemId":"error-1"}},"toolCallId":"call-2","toolName":"web_search","type":"tool-error"}`

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > provider-executed tools > single provider-executed tool call and result > should include provider-executed tool call and result content
func TestTSPortCore3_ProviderExecutedContent(t *testing.T) {
	r, _ := tsp3ProviderExecutedRun(t)
	got := r87cstreambContent(t, r.Content())
	list, _ := got.([]interface{})
	for _, p := range list {
		m, _ := p.(map[string]interface{})
		if (m["type"] == "tool-result" || m["type"] == "tool-error") && m["dynamic"] == false {
			delete(m, "dynamic")
		}
	}
	r87cstreambAssert(t, "content", got, `[`+tsp3WebCall1+`,`+tsp3WebResult1+`,`+tsp3WebCall2+`,`+tsp3WebError2+`]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > provider-executed tools > single provider-executed tool call and result > should include provider-executed tool call and result in the full stream
func TestTSPortCore3_ProviderExecutedFullStream(t *testing.T) {
	_, parts := tsp3ProviderExecutedRun(t)
	r87cstreambAssert(t, "full stream", tsp3Parts(parts), `[{"type":"start"},{"request":{},"type":"start-step","warnings":[]},
		{"dynamic":false,"id":"call-1","providerExecuted":true,"toolName":"web_search","type":"tool-input-start"},
		{"delta":"{ \"value\": \"value\" }","id":"call-1","type":"tool-input-delta"},
		{"id":"call-1","type":"tool-input-end"},
		`+tsp3WebCall1+`,`+tsp3WebResult1+`,`+tsp3WebCall2+`,`+tsp3WebError2+`,
		{"finishReason":"stop","rawFinishReason":"stop","response":{"id":"id-0","modelId":"mock-model-id","timestamp":"<now>"},"type":"finish-step","usage":`+r87cstreambUsageJSON+`},
		{"finishReason":"stop","rawFinishReason":"stop","stoppedBy":"model","totalUsage":`+r87cstreambUsageJSON+`,"type":"finish"}]`)
}

func tsp3PreliminaryRun(t *testing.T) (*StreamTextResult, []provider.StreamChunk) {
	t.Helper()
	return tsp3Collect(t, StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "image_generation", RawArguments: `{}`, ProviderExecuted: true, ProviderExecutedSet: true}},
			{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "image_generation", Result: map[string]interface{}{"result": "partial-image"}, Preliminary: true}},
			{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "image_generation", Result: map[string]interface{}{"result": "final-image"}}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: r87cstreambUsage()}}),
		Tools: []types.Tool{{Name: "image_generation", Type: types.ToolTypeProviderDefined, ProviderID: "test.image_generation", ProviderExecuted: true,
			Parameters: map[string]interface{}{"type": "object"}}},
		Prompt: "prompt", Internal: r87cstreambIDs(),
	})
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > provider-executed tools > provider-executed tool with preliminary result > should only include the final tool result in content
//
// The content part is compared field by field: Go's JSON projection drops an
// empty input map (omitempty), TS prints "input": {}.
func TestTSPortCore3_ProviderExecutedPreliminaryContent(t *testing.T) {
	r, _ := tsp3PreliminaryRun(t)
	var results []types.ToolResultContent
	for _, p := range r.Content() {
		if tr, ok := p.(types.ToolResultContent); ok {
			results = append(results, tr)
		}
	}
	if len(results) != 1 {
		t.Fatalf("content tool-results = %+v, want exactly the final one", results)
	}
	tr := results[0]
	if tr.ToolCallID != "call-1" || tr.ToolName != "image_generation" || !tr.ProviderExecuted || tr.Preliminary || tr.Dynamic ||
		!reflect.DeepEqual(tr.Input, map[string]interface{}{}) || !reflect.DeepEqual(tr.Result, map[string]interface{}{"result": "final-image"}) {
		t.Fatalf("content tool-result = %#v", tr)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > provider-executed tools > provider-executed tool error with structured object preserves error in ui message stream > should preserve structured error despite custom onError for provider-executed tools
func TestTSPortCore3_ProviderExecutedStructuredErrorUIStream(t *testing.T) {
	structured := map[string]interface{}{"type": "web_fetch_tool_result_error", "errorCode": "url_not_accessible"}
	isErr := true
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "web_fetch", RawArguments: `{ "url": "https://example.com" }`, ProviderExecuted: true, ProviderExecutedSet: true}},
			{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "web_fetch", Result: structured, IsError: &isErr, ProviderExecuted: true, ProviderExecutedSet: true}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: r87cstreambUsage()}}),
		Tools: []types.Tool{{Name: "web_fetch", Type: types.ToolTypeProviderDefined, ProviderID: "test.web_fetch", ProviderExecuted: true,
			Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"url": map[string]interface{}{"type": "string"}}, "required": []interface{}{"url"}}}},
		Prompt: "prompt", StopWhen: []StopCondition{StepCountIs(4)}, Internal: r87cstreambIDs(),
	})
	if err != nil {
		t.Fatal(err)
	}
	chunks, errs := r.ToUIMessageStream(context.Background(), UIMessageStreamResultOptions{OnError: func(error) string { return "Oops, an error occurred!" }})
	var errorText string
	found := false
	for c := range chunks {
		if c["type"] == "tool-output-error" && !found {
			errorText, _ = c["errorText"].(string)
			found = true
		}
	}
	for range errs {
	}
	if !found {
		t.Fatal("no tool-output-error chunk")
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(errorText), &parsed); err != nil || !reflect.DeepEqual(parsed, structured) {
		t.Fatalf("errorText = %q (%v), want the structured error as JSON", errorText, err)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > provider-executed tools > provider-executed tool result replay across steps > should preserve provider metadata when replaying the next step
func TestTSPortCore3_ProviderExecutedResultReplayPreservesMetadata(t *testing.T) {
	var mu sync.Mutex
	var prompts []interface{}
	search := r87cstreambCall("tool-search-call-1", "toolSearch", `{"arguments":{"paths":["get_weather"]},"call_id":null}`)
	search.ToolCall.ProviderExecuted, search.ToolCall.ProviderExecutedSet = true, true
	search.ToolCall.ProviderMetadata = map[string]interface{}{"openai": map[string]interface{}{"itemId": "tsc_123"}}
	tools := map[string]interface{}{"tools": []interface{}{map[string]interface{}{"type": "function", "name": "get_weather", "description": "Get the current weather at a specific location",
		"parameters": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"location": map[string]interface{}{"type": "string"}}, "required": []interface{}{"location"}}}}}
	first := []provider.StreamChunk{r87cstreambMeta("id-0"), search,
		{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "tool-search-call-1", ToolName: "toolSearch", Result: tools, ProviderExecuted: true, ProviderExecutedSet: true,
			ProviderMetadata: map[string]interface{}{"openai": map[string]interface{}{"itemId": "tso_123"}}}},
		r87cstreambCall("call-2", "get_weather", `{"location":"San Francisco, CA"}`),
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: r87cstreambUsage()}}
	second := append(append([]provider.StreamChunk{r87cstreambMeta("id-1")}, r87cstreambText("1", "Sunny.")...), r87cstreambFinish(types.FinishReasonStop, "stop"))
	r71streamRun(t, StreamTextOptions{
		Model: r87cstreambPromptModel(t, &prompts, &mu, first, second),
		Tools: []types.Tool{
			{Name: "toolSearch", Type: types.ToolTypeProviderDefined, ProviderID: "openai.tool_search", ProviderExecuted: true, Parameters: map[string]interface{}{"type": "object"}},
			{Name: "get_weather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"location": map[string]interface{}{"type": "string"}}, "required": []interface{}{"location"}},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return "sunny", nil
				}},
		},
		Prompt: "test-input", StopWhen: []StopCondition{StepCountIs(3)}, Internal: r87cstreambIDs(),
	})
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 2 {
		t.Fatalf("model calls = %d, want 2", len(prompts))
	}
	toolsJSON, _ := json.Marshal(tools)
	r87cstreambAssert(t, "second prompt", prompts[1], `[{"content":[{"text":"test-input","type":"text"}],"role":"user"},
		{"content":[
			{"input":{"arguments":{"paths":["get_weather"]},"call_id":null},"providerExecuted":true,"providerOptions":{"openai":{"itemId":"tsc_123"}},"toolCallId":"tool-search-call-1","toolName":"toolSearch","type":"tool-call"},
			{"output":{"type":"json","value":`+string(toolsJSON)+`},"providerOptions":{"openai":{"itemId":"tso_123"}},"toolCallId":"tool-search-call-1","toolName":"toolSearch","type":"tool-result"},
			{"input":{"location":"San Francisco, CA"},"toolCallId":"call-2","toolName":"get_weather","type":"tool-call"}],"role":"assistant"},
		{"content":[{"output":{"type":"text","value":"sunny"},"toolCallId":"call-2","toolName":"get_weather","type":"tool-result"}],"role":"tool"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > provider-executed dynamic tools > single provider-executed dynamic tool with input streaming > should set dynamic and providerExecuted in content
func TestTSPortCore3_ProviderExecutedDynamicContent(t *testing.T) {
	md := map[string]interface{}{"anthropic": map[string]interface{}{"serverName": "echo"}}
	r, _ := tsp3Collect(t, StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}},
			{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "cityAttractions", ProviderExecuted: true, ProviderExecutedSet: true, Dynamic: true, ProviderMetadata: md}},
			{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: `{ "city": "San Francisco" }`},
			{Type: provider.ChunkTypeToolInputEnd, ToolCall: &types.ToolCall{ID: "call-1"}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "cityAttractions", Arguments: map[string]interface{}{"city": "San Francisco"}, RawArguments: `{ "city": "San Francisco" }`, ProviderExecuted: true, ProviderExecutedSet: true, Dynamic: true, ProviderMetadata: md}},
			{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "cityAttractions", Result: map[string]interface{}{"status": "success", "text": "The weather in San Francisco is 72°F"}, ProviderExecuted: true, ProviderExecutedSet: true, Dynamic: true, ProviderMetadata: md}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: r87cstreambUsage()}}),
		Prompt: "prompt", Internal: r87cstreambIDs(),
	})
	r87cstreambAssert(t, "content", r87cstreambContent(t, r.Content()), `[
		{"dynamic":true,"input":{"city":"San Francisco"},"providerExecuted":true,"providerMetadata":{"anthropic":{"serverName":"echo"}},"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-call"},
		{"dynamic":true,"input":{"city":"San Francisco"},"output":{"status":"success","text":"The weather in San Francisco is 72°F"},"providerExecuted":true,"providerMetadata":{"anthropic":{"serverName":"echo"}},"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-result"}]`)
}

// tsp3ToolErrorRun is the TS beforeEach of 'tool execution errors': tool1
// throws "test error".
func tsp3ToolErrorRun(t *testing.T) *StreamTextResult {
	t.Helper()
	steps := []provider.StreamChunk{
		{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id"}},
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}, RawArguments: `{ "value": "value" }`}},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: r72streamTestUsage},
	}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, steps), Prompt: "test-input",
		Tools: []types.Tool{r71streamTool1(true, errors.New("test error"), nil)}, OnError: func(context.Context, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution errors > redactToolErrors: true > should redact the tool error in toUIMessageStream
func TestTSPortCore3_RedactToolErrorsUIMessageStream(t *testing.T) {
	redact := true
	chunks, errs := tsp3ToolErrorRun(t).ToUIMessageStream(context.Background(), UIMessageStreamResultOptions{RedactToolErrors: &redact})
	var got []UIMessageChunk
	for c := range chunks {
		if c["type"] == "tool-output-error" {
			got = append(got, c)
		}
	}
	for range errs {
	}
	want := []UIMessageChunk{{"type": "tool-output-error", "toolCallId": "call-1", "errorText": "An error occurred."}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tool-output-error chunks = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution errors > redactToolErrors: true > should redact the tool error in toUIMessageStreamResponse
func TestTSPortCore3_RedactToolErrorsUIMessageStreamResponse(t *testing.T) {
	redact := true
	resp, err := tsp3ToolErrorRun(t).ToUIMessageStreamResponse(context.Background(), nil, UIMessageStreamResultOptions{RedactToolErrors: &redact})
	if err != nil {
		t.Fatal(err)
	}
	body := r78streamReadBody(t, resp.Body)
	if !strings.Contains(body, `"errorText":"An error occurred."`) || strings.Contains(body, "test error") {
		t.Fatalf("body = %s", body)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution errors > redactToolErrors: true > should redact the tool error in pipeUIMessageStreamToResponse
func TestTSPortCore3_RedactToolErrorsPipeUIMessageStreamToResponse(t *testing.T) {
	redact := true
	rec := httptest.NewRecorder()
	if err := tsp3ToolErrorRun(t).PipeUIMessageStreamToResponse(context.Background(), rec, UIMessageStreamResultOptions{RedactToolErrors: &redact}); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"errorText":"An error occurred."`) || strings.Contains(body, "test error") {
		t.Fatalf("body = %s", body)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > provider-executed tools > provider-executed tool with preliminary result > should include the preliminary flag in the full stream
//
// TS enriches a preliminary provider-executed result with the call's
// input and providerExecuted: true; Go used to forward the preliminary result as
// the model sent it, so both were missing on the first part (fixed in stream.go).
func TestTSPortCore3_ProviderExecutedPreliminaryFullStream(t *testing.T) {
	_, parts := tsp3PreliminaryRun(t)
	var results []map[string]interface{}
	for _, p := range tsp3Parts(parts) {
		if p["type"] == "tool-result" {
			results = append(results, p)
		}
	}
	r87cstreambAssert(t, "tool-result parts", results, `[
		{"input":{},"output":{"result":"partial-image"},"preliminary":true,"providerExecuted":true,"toolCallId":"call-1","toolName":"image_generation","type":"tool-result"},
		{"input":{},"output":{"result":"final-image"},"providerExecuted":true,"toolCallId":"call-1","toolName":"image_generation","type":"tool-result"}]`)
}
