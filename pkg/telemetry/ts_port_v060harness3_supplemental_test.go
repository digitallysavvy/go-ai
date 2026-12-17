package telemetry

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// h3Exact compares every attribute of a span with want (the TS inline
// snapshot of its attributes). String values holding JSON compare as JSON.
func h3Exact(t *testing.T, s sdktrace.ReadOnlySpan, want map[string]interface{}) {
	t.Helper()
	norm := func(v interface{}) interface{} {
		if str, ok := v.(string); ok && (strings.HasPrefix(str, "{") || strings.HasPrefix(str, "[")) {
			var out interface{}
			if json.Unmarshal([]byte(str), &out) == nil {
				return out
			}
		}
		return v
	}
	got := map[string]interface{}{}
	for _, kv := range s.Attributes() {
		got[string(kv.Key)] = norm(kv.Value.AsInterface())
	}
	w := map[string]interface{}{}
	for k, v := range want {
		w[k] = norm(v)
	}
	if !reflect.DeepEqual(got, w) {
		t.Errorf("%s attributes:\n got  %v\n want %v", s.Name(), got, w)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > supplemental attributes > exports flat runtime context attribute keys
func TestTSPortH3RuntimeContextFlatKeys(t *testing.T) {
	h := newH3(t, func(o *OpenTelemetryOptions) { o.RuntimeContext = true })
	h.ctx = h.i.OnStart(h.ctx, TelemetryStartEvent{CallID: h.id, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4",
		Settings: h.set, RuntimeContext: map[string]interface{}{"foo.bar": "baz"}})
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, OperationType: "ai.generateText", Settings: h.set, FinishReason: "stop"})
	root := h.rec.Ended()[0]
	if v, _ := attrValue(root, "ai.settings.context.foo.bar"); v != "baz" {
		t.Errorf("ai.settings.context.foo.bar = %v, want baz", v)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > supplemental attributes > exports nested runtime context attributes
func TestTSPortH3RuntimeContextNestedKeys(t *testing.T) {
	h := newH3(t, func(o *OpenTelemetryOptions) { o.RuntimeContext = true })
	h.ctx = h.i.OnStart(h.ctx, TelemetryStartEvent{CallID: h.id, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4",
		Settings: h.set, RuntimeContext: map[string]interface{}{"foo": map[string]interface{}{"bar": "baz"}}})
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, OperationType: "ai.generateText", Settings: h.set, FinishReason: "stop"})
	root := h.rec.Ended()[0]
	if v, _ := attrValue(root, "ai.settings.context.foo.bar"); v != "baz" {
		t.Errorf("ai.settings.context.foo.bar = %v, want baz", v)
	}
}

func h3Detailed() TelemetryUsage {
	return TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30),
		NoCacheInputTokens: i64(7), CacheReadInputTokens: i64(2), CacheCreationInputTokens: i64(1),
		OutputTextTokens: i64(15), ReasoningTokens: i64(5)}
}

const h3MsgOut = `[{"role":"assistant","parts":[{"type":"text","content":"Hello world"}],"finish_reason":"stop"}]`

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > supplemental attributes > emits supplemental AI SDK attributes on existing spans when enabled
func TestTSPortH3SupplementalEnabled(t *testing.T) {
	h := newH3(t, func(o *OpenTelemetryOptions) {
		o.Usage, o.ProviderMetadata, o.Embedding, o.Reranking, o.RuntimeContext, o.Headers, o.ToolChoice, o.Schema = true, true, true, true, true, true, true, true
	})
	meta := map[string]interface{}{"openai": map[string]interface{}{"response": "metadata"}}
	temp, maxTokens, retries := 0.7, 100, 2
	h.ctx = h.i.OnStart(h.ctx, TelemetryStartEvent{CallID: h.id, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4",
		Messages:    userHello(),
		Temperature: &temp, MaxOutputTokens: &maxTokens, MaxRetries: &retries, Settings: h.set,
		Headers: map[string]string{"x-request-id": "request-123"}, RuntimeContext: map[string]interface{}{"userId": "user-123"}})
	h.ctx = h.i.OnStepStart(h.ctx, TelemetryStepStartEvent{CallID: h.id, Settings: h.set, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4",
		ToolChoice: types.ToolChoice{Type: types.ToolChoiceAuto}})
	h.callStart(nil)
	h.callEnd(func(e *LanguageModelCallEndEvent) { e.Usage = h3Detailed(); e.ProviderMetadata = meta })
	h.toolStart(nil)
	h.toolEnd(true, 42)
	h.stepFinish(func(e *TelemetryStepEndEvent) { e.Usage = h3Detailed(); e.ProviderMetadata = meta })
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, OperationType: "ai.generateText", Settings: h.set, FinishReason: "stop", Text: "Hello world",
		Usage: h3Detailed(), ProviderMetadata: meta})

	usage := map[string]interface{}{
		"ai.usage.inputTokenDetails.noCacheTokens": int64(7), "ai.usage.outputTokenDetails.reasoningTokens": int64(5), "ai.usage.outputTokenDetails.textTokens": int64(15),
		"ai.response.providerMetadata": `{"openai":{"response":"metadata"}}`,
	}
	merge := func(base map[string]interface{}) map[string]interface{} {
		for k, v := range usage {
			base[k] = v
		}
		return base
	}
	sp := h.started()
	if len(sp) != 4 {
		t.Fatalf("spans = %d", len(sp))
	}
	h3Exact(t, sp[0], merge(map[string]interface{}{
		"ai.request.headers.x-request-id": "request-123", "ai.settings.context.userId": "user-123",
		"gen_ai.input.messages": `[{"role":"user","parts":[{"type":"text","content":"Hello"}]}]`, "gen_ai.operation.name": "invoke_agent", "gen_ai.provider.name": "openai",
		"gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4", "gen_ai.request.temperature": 0.7,
		"gen_ai.output.messages": h3MsgOut, "gen_ai.response.finish_reasons": []string{"stop"},
		"gen_ai.usage.cache_creation.input_tokens": int64(1), "gen_ai.usage.cache_read.input_tokens": int64(2),
		"gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)}))
	h3Exact(t, sp[1], merge(map[string]interface{}{
		"ai.prompt.toolChoice": `{"type":"auto"}`, "ai.request.headers.x-request-id": "request-123", "ai.settings.context.userId": "user-123", "gen_ai.operation.name": "agent_step"}))
	h3Exact(t, sp[2], merge(map[string]interface{}{
		"gen_ai.operation.name": "chat", "gen_ai.provider.name": "openai", "gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4", "gen_ai.request.temperature": 0.7,
		"gen_ai.client.operation.duration": int64(1), "gen_ai.output.messages": h3MsgOut, "gen_ai.response.finish_reasons": []string{"stop"},
		"gen_ai.response.id": "test-response-id", "gen_ai.response.model": "gpt-4",
		"gen_ai.usage.cache_creation.input_tokens": int64(1), "gen_ai.usage.cache_read.input_tokens": int64(2),
		"gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)}))
	h3Exact(t, sp[3], map[string]interface{}{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.call.arguments": `{"query":"test"}`, "gen_ai.tool.call.id": "tool-call-1",
		"gen_ai.tool.name": "myTool", "gen_ai.tool.type": "function", "gen_ai.execute_tool.duration": 0.042, "gen_ai.tool.call.result": `{"result":"ok"}`})
}

func h3SupplementalPlain(t *testing.T, opts func(*OpenTelemetryOptions), withModelCall bool, ctxAndHeaders bool) []sdktrace.ReadOnlySpan {
	h := newH3(t, opts)
	temp, maxTokens, retries := 0.7, 100, 2
	start := TelemetryStartEvent{CallID: h.id, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4", Messages: userHello(),
		Temperature: &temp, MaxOutputTokens: &maxTokens, MaxRetries: &retries, Settings: h.set}
	if ctxAndHeaders {
		start.Headers = map[string]string{"authorization": "secret"}
		start.RuntimeContext = map[string]interface{}{"userId": "user-123"}
	}
	h.ctx = h.i.OnStart(h.ctx, start)
	h.stepStart()
	if withModelCall {
		h.callStart(nil)
		h.callEnd(nil)
	}
	h.toolStart(nil)
	h.toolEnd(true, 42)
	h.stepFinish(nil)
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, OperationType: "ai.generateText", Settings: h.set, FinishReason: "stop", Text: "Hello world",
		Usage: TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)}})
	return h.started()
}

func userHello() []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > supplemental attributes > only emits explicitly enabled supplemental attributes
func TestTSPortH3SupplementalOnlyExplicit(t *testing.T) {
	sp := h3SupplementalPlain(t, func(o *OpenTelemetryOptions) { o.RuntimeContext, o.ProviderMetadata, o.Usage = true, true, true }, true, true)
	root := map[string]interface{}{"ai.settings.context.userId": "user-123", "gen_ai.input.messages": `[{"role":"user","parts":[{"type":"text","content":"Hello"}]}]`,
		"gen_ai.operation.name": "invoke_agent", "gen_ai.provider.name": "openai", "gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4", "gen_ai.request.temperature": 0.7,
		"gen_ai.output.messages": h3MsgOut, "gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)}
	h3Exact(t, sp[0], root)
	h3Exact(t, sp[1], map[string]interface{}{"ai.settings.context.userId": "user-123", "gen_ai.operation.name": "agent_step"})
	h3Exact(t, sp[2], map[string]interface{}{"gen_ai.operation.name": "chat", "gen_ai.provider.name": "openai", "gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4",
		"gen_ai.request.temperature": 0.7, "gen_ai.client.operation.duration": int64(1), "gen_ai.output.messages": h3MsgOut, "gen_ai.response.finish_reasons": []string{"stop"},
		"gen_ai.response.id": "test-response-id", "gen_ai.response.model": "gpt-4", "gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)})
	h3Exact(t, sp[3], map[string]interface{}{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.call.arguments": `{"query":"test"}`, "gen_ai.tool.call.id": "tool-call-1",
		"gen_ai.tool.name": "myTool", "gen_ai.tool.type": "function", "gen_ai.execute_tool.duration": 0.042, "gen_ai.tool.call.result": `{"result":"ok"}`})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > supplemental attributes > does not emit disabled supplemental attributes
func TestTSPortH3SupplementalDisabled(t *testing.T) {
	sp := h3SupplementalPlain(t, func(o *OpenTelemetryOptions) { o.Usage = true }, false, false)
	h3Exact(t, sp[0], map[string]interface{}{"gen_ai.input.messages": `[{"role":"user","parts":[{"type":"text","content":"Hello"}]}]`, "gen_ai.operation.name": "invoke_agent",
		"gen_ai.provider.name": "openai", "gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4", "gen_ai.request.temperature": 0.7,
		"gen_ai.output.messages": h3MsgOut, "gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)})
	h3Exact(t, sp[1], map[string]interface{}{"gen_ai.operation.name": "agent_step"})
	h3Exact(t, sp[2], map[string]interface{}{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.call.arguments": `{"query":"test"}`, "gen_ai.tool.call.id": "tool-call-1",
		"gen_ai.tool.name": "myTool", "gen_ai.tool.type": "function", "gen_ai.execute_tool.duration": 0.042, "gen_ai.tool.call.result": `{"result":"ok"}`})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onError > records error on root, step, and chat spans
func TestTSPortH3OnErrorRecordsOnRootStepAndChat(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.i.OnError(h.ctx, TelemetryErrorEvent{CallID: h.id, Settings: h.set, Error: errors.New("something went wrong")})
	want := []string{"invoke_agent gpt-4", "step 1", "chat gpt-4"}
	sp := h.started()
	if len(sp) != len(want) {
		t.Fatalf("spans = %d", len(sp))
	}
	for i, s := range sp {
		if s.Name() != want[i] || !ended(s) || s.Status().Code != codes.Error || s.Status().Description != "something went wrong" {
			t.Errorf("span %d = %s ended=%v status=%+v", i, s.Name(), ended(s), s.Status())
		}
	}
}

func h3ToolCallPart() types.ToolCallContent {
	return types.ToolCallContent{ToolCallID: "tool-call-1", ToolName: "myTool", Input: `{"query":"test"}`, Arguments: map[string]interface{}{"query": "test"}}
}

// h3Loop runs the two-step tool loop of the TS lifecycle tests.
func h3Loop(h *h3, withContent bool) {
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.FinishReason = "tool-calls"
		if withContent {
			e.Content = []types.ContentPart{h3ToolCallPart()}
		}
	})
	h.toolStart(nil)
	h.toolEnd(true, 42)
	h.stepFinish(func(e *TelemetryStepEndEvent) {
		e.FinishReason = "tool-calls"
		e.Text = ""
		e.ToolCalls = []types.ToolCall{{ID: "tool-call-1", ToolName: "myTool", Arguments: map[string]interface{}{"query": "test"}}}
	})
	h.ctx = h.i.OnStepStart(h.ctx, TelemetryStepStartEvent{CallID: h.id, Settings: h.set, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4", StepNumber: 1})
	h.callStart(nil)
	h.callEnd(nil)
	h.stepFinish(func(e *TelemetryStepEndEvent) { e.StepNumber = 1 })
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, OperationType: "ai.generateText", Settings: h.set, FinishReason: "stop", Text: "Hello world",
		Usage: TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)}})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > full lifecycle > creates correct span hierarchy for multi-step tool loop
func TestTSPortH3LifecycleSpanHierarchy(t *testing.T) {
	h := newH3(t)
	h3Loop(h, true)
	want := []string{"invoke_agent gpt-4", "step 1", "chat gpt-4", "execute_tool myTool", "step 2", "chat gpt-4"}
	sp := h.started()
	if len(sp) != len(want) {
		t.Fatalf("spans = %d, want %d", len(sp), len(want))
	}
	for i, s := range sp {
		if s.Name() != want[i] || !ended(s) {
			t.Errorf("span %d = %s ended=%v, want %s ended", i, s.Name(), ended(s), want[i])
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > full lifecycle > full trace snapshot for single-step generateText
func TestTSPortH3LifecycleSingleStepSnapshot(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(nil)
	h.stepFinish(nil)
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, OperationType: "ai.generateText", Settings: h.set, FinishReason: "stop", Text: "Hello world",
		Usage: TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)}})
	sp := h.started()
	if len(sp) != 3 {
		t.Fatalf("spans = %d", len(sp))
	}
	h3Exact(t, sp[0], map[string]interface{}{"gen_ai.input.messages": `[{"role":"user","parts":[{"type":"text","content":"Hello"}]}]`, "gen_ai.operation.name": "invoke_agent",
		"gen_ai.provider.name": "openai", "gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4", "gen_ai.request.temperature": 0.7,
		"gen_ai.output.messages": h3MsgOut, "gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)})
	h3Exact(t, sp[1], map[string]interface{}{"gen_ai.operation.name": "agent_step"})
	h3Exact(t, sp[2], map[string]interface{}{"gen_ai.operation.name": "chat", "gen_ai.provider.name": "openai", "gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4",
		"gen_ai.request.temperature": 0.7, "gen_ai.client.operation.duration": int64(1), "gen_ai.output.messages": h3MsgOut, "gen_ai.response.finish_reasons": []string{"stop"},
		"gen_ai.response.id": "test-response-id", "gen_ai.response.model": "gpt-4", "gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)})
	for _, s := range sp {
		if !ended(s) {
			t.Errorf("%s not ended", s.Name())
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > full lifecycle > full trace snapshot for multi-step tool loop
func TestTSPortH3LifecycleMultiStepSnapshot(t *testing.T) {
	h := newH3(t)
	h3Loop(h, false)
	sp := h.started()
	if len(sp) != 6 {
		t.Fatalf("spans = %d", len(sp))
	}
	chat := func(finish, reason string) map[string]interface{} {
		return map[string]interface{}{"gen_ai.operation.name": "chat", "gen_ai.provider.name": "openai", "gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4",
			"gen_ai.request.temperature": 0.7, "gen_ai.client.operation.duration": int64(1),
			"gen_ai.output.messages":         `[{"role":"assistant","parts":[{"type":"text","content":"Hello world"}],"finish_reason":"` + reason + `"}]`,
			"gen_ai.response.finish_reasons": []string{finish}, "gen_ai.response.id": "test-response-id", "gen_ai.response.model": "gpt-4",
			"gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)}
	}
	h3Exact(t, sp[0], map[string]interface{}{"gen_ai.input.messages": `[{"role":"user","parts":[{"type":"text","content":"Hello"}]}]`, "gen_ai.operation.name": "invoke_agent",
		"gen_ai.provider.name": "openai", "gen_ai.request.max_tokens": int64(100), "gen_ai.request.model": "gpt-4", "gen_ai.request.temperature": 0.7,
		"gen_ai.output.messages": h3MsgOut, "gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)})
	h3Exact(t, sp[1], map[string]interface{}{"gen_ai.operation.name": "agent_step"})
	h3Exact(t, sp[2], chat("tool-calls", "tool_call"))
	h3Exact(t, sp[3], map[string]interface{}{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.call.arguments": `{"query":"test"}`, "gen_ai.tool.call.id": "tool-call-1",
		"gen_ai.tool.name": "myTool", "gen_ai.tool.type": "function", "gen_ai.execute_tool.duration": 0.042, "gen_ai.tool.call.result": `{"result":"ok"}`})
	h3Exact(t, sp[4], map[string]interface{}{"gen_ai.operation.name": "agent_step"})
	h3Exact(t, sp[5], chat("stop", "stop"))
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > full lifecycle > does not use ai.* attribute prefix anywhere
func TestTSPortH3LifecycleNoAIPrefix(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(nil)
	h.toolStart(nil)
	h.toolEnd(true, 42)
	h.stepFinish(nil)
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, OperationType: "ai.generateText", Settings: h.set, FinishReason: "stop", Text: "Hello world",
		Usage: TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)}})
	for _, s := range h.started() {
		for _, kv := range s.Attributes() {
			if strings.HasPrefix(string(kv.Key), "ai.") {
				t.Errorf("%s has attribute %s", s.Name(), kv.Key)
			}
		}
	}
}
