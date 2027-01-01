package telemetry_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

func l4TextResult(text, id, modelID string, millis int64) *types.GenerateResult {
	return &types.GenerateResult{Text: text, Content: []types.ContentPart{types.TextContent{Text: text}}, FinishReason: types.FinishReasonStop, Usage: l4Usage(),
		ResponseMetadata: &types.ResponseMetadata{ID: id, ModelID: modelID, Timestamp: time.UnixMilli(millis)}}
}

func l4Tool1(execute func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error)) types.Tool {
	// The key order of zod's JSON schema output, which ai.prompt.tools keeps.
	params, err := schema.NewOrderedSchema([]byte(`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"value":{"type":"string"}},"required":["value"],"additionalProperties":false}`))
	if err != nil {
		panic(err)
	}
	return types.Tool{Name: "tool1", Execute: execute, Parameters: params}
}

func l4ToolCallResult() *types.GenerateResult {
	return &types.GenerateResult{FinishReason: types.FinishReasonStop, Usage: l4Usage(),
		ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}, RawArguments: `{ "value": "value" }`}},
		Content:   []types.ContentPart{types.ToolCallContent{ToolCallID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}}}}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should record telemetry data when isEnabled is not explicitly set
func TestTSPortH4LegacyGenerateTextDefaultEnabled(t *testing.T) {
	rec, tel := l4Run(t, nil)
	model := l3Model()
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return l4TextResult("Hello, world!", "test-id-default-enabled", "mock-model-id", 10000), nil
	}
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "prompt", Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	l4Check(t, rec, l4Snapshot(t, "generateText > should record telemetry data when isEnabled is not explicitly set"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should record telemetry data when enabled
func TestTSPortH4LegacyGenerateTextEnabled(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) {
		o.IsEnabled, o.FunctionID = telemetry.Bool(true), "test-function-id"
		o.IncludeRuntimeContext = map[string]bool{"test1": true, "test2": true}
	})
	model := l3Model()
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		res := l4TextResult("Hello, world!", "test-id-from-model", "test-response-model-id", 10000)
		res.ProviderMetadata = map[string]interface{}{"testProvider": map[string]interface{}{"testKey": "testValue"}}
		return res, nil
	}
	topK, topP, freq, pres, temp := 1, 0.2, 0.3, 0.4, 0.5
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "prompt", Telemetry: tel,
		TopK: &topK, TopP: &topP, FrequencyPenalty: &freq, PresencePenalty: &pres, Temperature: &temp,
		RuntimeContext: map[string]interface{}{"test1": "value1", "test2": false}, StopSequences: []string{"stop"},
		Headers: map[string]string{"header1": "value1", "header2": "value2"}}); err != nil {
		t.Fatal(err)
	}
	// TS topK is a number (0.1 in the test); the Go option is an int, so 1.
	l4Check(t, rec, l4Snapshot(t, "generateText > should record telemetry data when enabled"), map[int]map[string]interface{}{
		0: {"ai.settings.topK": float64(1)}, 1: {"ai.settings.topK": float64(1), "gen_ai.request.top_k": float64(1)}})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should record successful tool call
func TestTSPortH4LegacyGenerateTextToolCall(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	model := l3Model()
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		res := l4ToolCallResult()
		res.ResponseMetadata = &types.ResponseMetadata{ID: "test-id", ModelID: "mock-model-id", Timestamp: time.UnixMilli(0)}
		return res, nil
	}
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		Tools: []types.Tool{l4Tool1(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "result1", nil
		})}}); err != nil {
		t.Fatal(err)
	}
	l4Check(t, rec, l4Snapshot(t, "generateText > should record successful tool call"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should include configured runtime context on tool call spans
func TestTSPortH4LegacyGenerateTextToolCallRuntimeContext(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) {
		o.IsEnabled, o.IncludeRuntimeContext = telemetry.Bool(true), map[string]bool{"requestId": true}
	})
	model := l3Model()
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return l4ToolCallResult(), nil
	}
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		RuntimeContext: map[string]interface{}{"requestId": "request-123", "privateValue": "excluded"},
		Tools: []types.Tool{l4Tool1(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "result1", nil
		})}}); err != nil {
		t.Fatal(err)
	}
	for _, s := range rec.Started() {
		if s.Name() != "ai.toolCall" {
			continue
		}
		a := map[string]interface{}{}
		for _, kv := range s.Attributes() {
			a[string(kv.Key)] = kv.Value.AsInterface()
		}
		if a["ai.settings.context.requestId"] != "request-123" {
			t.Errorf("ai.settings.context.requestId = %v", a["ai.settings.context.requestId"])
		}
		if v, has := a["ai.settings.context.privateValue"]; has {
			t.Errorf("ai.settings.context.privateValue = %v, want it left out", v)
		}
		return
	}
	t.Fatal("no ai.toolCall span")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should record error on tool call
func TestTSPortH4LegacyGenerateTextToolCallError(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	model := l3Model()
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return l4ToolCallResult(), nil
	}
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		Tools: []types.Tool{l4Tool1(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New("Tool execution failed")
		})}}); err != nil {
		t.Fatal(err)
	}
	spans := rec.Started()
	if len(spans) != 3 || spans[0].Name() != "ai.generateText" || spans[1].Name() != "ai.generateText.doGenerate" || spans[2].Name() != "ai.toolCall" {
		var names []string
		for _, s := range spans {
			names = append(names, s.Name())
		}
		t.Fatalf("spans = %v", names)
	}
	tool := spans[2]
	if tool.Status().Code != codes.Error || tool.Status().Description != "Tool execution failed" {
		t.Errorf("status = %+v, want code Error and description %q", tool.Status(), "Tool execution failed")
	}
	events := tool.Events()
	if len(events) != 1 || events[0].Name != "exception" {
		t.Fatalf("events = %+v, want one exception event", events)
	}
	attrs := map[string]interface{}{}
	for _, kv := range events[0].Attributes {
		attrs[string(kv.Key)] = kv.Value.AsInterface()
	}
	// TS records {name, message, stack}; its mock tracer keeps those keys and
	// a real OpenTelemetry SDK writes exception.type, exception.message and
	// exception.stacktrace. Go has no JS stack, so message and type are
	// asserted (span.go recordSpanException).
	if attrs["exception.message"] != "Tool execution failed" || attrs["exception.type"] != "Error" {
		t.Errorf("exception attributes = %v", attrs)
	}
}

func l4Attr(t *testing.T, rec *tracetest.SpanRecorder, span, key string) interface{} {
	t.Helper()
	for _, s := range rec.Started() {
		if s.Name() == span {
			for _, kv := range s.Attributes() {
				if string(kv.Key) == key {
					return kv.Value.AsInterface()
				}
			}
			return nil
		}
	}
	t.Fatalf("no span %q", span)
	return nil
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should record reasoning in telemetry when present
func TestTSPortH4LegacyGenerateTextReasoning(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	model := l3Model()
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{Text: "Hello, world!", FinishReason: types.FinishReasonStop, Usage: l4Usage(), Content: []types.ContentPart{
			types.ReasoningContent{Text: "I will open the conversation with witty banter.", ProviderMetadata: json.RawMessage(`{"testProvider":{"signature":"signature"}}`)},
			types.ReasoningContent{Text: "", ProviderMetadata: json.RawMessage(`{"testProvider":{"redactedData":"redacted-reasoning-data"}}`)},
			types.TextContent{Text: "Hello, world!"}}}, nil
	}
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "test-input", Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	const want = "I will open the conversation with witty banter.\n"
	for _, span := range []string{"ai.generateText", "ai.generateText.doGenerate"} {
		if got := l4Attr(t, rec, span, "ai.response.reasoning"); got != want {
			t.Errorf("%s ai.response.reasoning = %#v, want %q", span, got, want)
		}
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should record total usage across steps in root span
func TestTSPortH4LegacyGenerateTextTotalUsageAcrossSteps(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	model := l3Model()
	usage := func(in, out int64) types.Usage {
		total := in + out
		return types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total, InputDetails: &types.InputTokenDetails{NoCacheTokens: &in}, OutputDetails: &types.OutputTokenDetails{TextTokens: &out}}
	}
	calls := 0
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		calls++
		if calls == 1 {
			res := l4ToolCallResult()
			res.FinishReason, res.Usage = types.FinishReasonToolCalls, usage(5, 20)
			return res, nil
		}
		return &types.GenerateResult{Text: "Final answer.", Content: []types.ContentPart{types.TextContent{Text: "Final answer."}}, FinishReason: types.FinishReasonStop, Usage: usage(10, 15)}, nil
	}
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, StopWhen: []ai.StopCondition{ai.IsStepCount(2)},
		Tools: []types.Tool{l4Tool1(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "result1", nil
		})}}); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int64{"ai.usage.inputTokens": 15, "ai.usage.outputTokens": 35, "ai.usage.totalTokens": 50} {
		if got := l4Attr(t, rec, "ai.generateText", key); got != want {
			t.Errorf("root %s = %#v, want %d", key, got, want)
		}
	}
}
