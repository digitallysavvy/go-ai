package telemetry_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func l4StreamMeta() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0)}}
}

func l4StreamFinish(meta string) provider.StreamChunk {
	u := l4Usage()
	c := provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u}
	if meta != "" {
		c.ProviderMetadata = json.RawMessage(meta)
	}
	return c
}

// l4StreamModel is createStreamTestModel: the same chunks for every call.
func l4StreamModel(chunks ...provider.StreamChunk) *testutil.MockLanguageModel {
	model := l3Model()
	model.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream(chunks), nil
	}
	return model
}

func l4HelloStream() *testutil.MockLanguageModel {
	return l4StreamModel(l4StreamMeta(),
		provider.StreamChunk{Type: provider.ChunkTypeText, Text: "Hello"}, provider.StreamChunk{Type: provider.ChunkTypeText, Text: ", "},
		provider.StreamChunk{Type: provider.ChunkTypeText, Text: "world!"}, l4StreamFinish(`{"testProvider":{"testKey":"testValue"}}`))
}

func l4ToolStream() *testutil.MockLanguageModel {
	return l4StreamModel(l4StreamMeta(),
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}, RawArguments: `{ "value": "value" }`}},
		l4StreamFinish(""))
}

func l4Consume(t *testing.T, opts ai.StreamTextOptions) {
	t.Helper()
	res, err := ai.StreamText(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText > should record telemetry data when isEnabled is not explicitly set
func TestTSPortH4LegacyStreamTextDefaultEnabled(t *testing.T) {
	rec, tel := l4Run(t, nil)
	l4Consume(t, ai.StreamTextOptions{Model: l4HelloStream(), Prompt: "test-input", Telemetry: tel})
	l4Check(t, rec, l4Snapshot(t, "streamText > should record telemetry data when isEnabled is not explicitly set"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText > should record telemetry data when enabled
func TestTSPortH4LegacyStreamTextEnabled(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) {
		o.IsEnabled, o.FunctionID = telemetry.Bool(true), "test-function-id"
		o.IncludeRuntimeContext = map[string]bool{"test1": true, "test2": true}
	})
	topK, topP, freq, pres, temp := 1, 0.2, 0.3, 0.4, 0.5
	l4Consume(t, ai.StreamTextOptions{Model: l4HelloStream(), Prompt: "test-input", Telemetry: tel,
		TopK: &topK, TopP: &topP, FrequencyPenalty: &freq, PresencePenalty: &pres, Temperature: &temp,
		RuntimeContext: map[string]interface{}{"test1": "value1", "test2": false}, StopSequences: []string{"stop"},
		Headers: map[string]string{"header1": "value1", "header2": "value2"}})
	// TS topK is a number (0.1 in the test); the Go option is an int, so 1.
	l4Check(t, rec, l4Snapshot(t, "streamText > should record telemetry data when enabled"), map[int]map[string]interface{}{
		0: {"ai.settings.topK": float64(1)}, 1: {"ai.settings.topK": float64(1), "gen_ai.request.top_k": float64(1)}})
}

func l4StreamTool(execute func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error)) []types.Tool {
	return []types.Tool{l4Tool1(execute)}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText > should record successful tool call
func TestTSPortH4LegacyStreamTextToolCall(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	l4Consume(t, ai.StreamTextOptions{Model: l4ToolStream(), Prompt: "test-input", Telemetry: tel,
		Tools: l4StreamTool(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return in["value"].(string) + "-result", nil
		})})
	l4Check(t, rec, l4Snapshot(t, "streamText > should record successful tool call"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText > should record error on tool call
func TestTSPortH4LegacyStreamTextToolCallError(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	l4Consume(t, ai.StreamTextOptions{Model: l4ToolStream(), Prompt: "test-input", Telemetry: tel,
		Tools: l4StreamTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New("Tool execution failed")
		})})
	spans := rec.Started()
	if len(spans) != 3 || spans[0].Name() != "ai.streamText" || spans[1].Name() != "ai.streamText.doStream" || spans[2].Name() != "ai.toolCall" {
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
	// TS records {name, message, stack}; see the generateText case.
	if attrs["exception.message"] != "Tool execution failed" || attrs["exception.type"] != "Error" {
		t.Errorf("exception attributes = %v", attrs)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText > should record reasoning in telemetry when present
func TestTSPortH4LegacyStreamTextReasoning(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	model := l4StreamModel(l4StreamMeta(),
		provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "1"},
		provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "1", Reasoning: "This is my reasoning "},
		provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "1", Reasoning: "about the problem."},
		provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "1"},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "2", Text: "Hello, world!"},
		l4StreamFinish(""))
	l4Consume(t, ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel})
	const want = "This is my reasoning about the problem."
	for _, span := range []string{"ai.streamText", "ai.streamText.doStream"} {
		if got := l4Attr(t, rec, span, "ai.response.reasoning"); got != want {
			t.Errorf("%s ai.response.reasoning = %#v, want %q", span, got, want)
		}
	}
}
