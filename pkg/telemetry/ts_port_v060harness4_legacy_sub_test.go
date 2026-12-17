package telemetry_test

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// l4ToolContext is the TS test's executeTool integration: it records
// `${callId}:${toolCallId}` while the tool runs. ExecuteTool reads the pair
// from the context (telemetry.ToolCallFromContext).
type l4ToolContext struct {
	telemetry.NoopTelemetryIntegration
	mu     *sync.Mutex
	active *string
}

func (i l4ToolContext) ExecuteTool(ctx context.Context, _ string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	call, _ := telemetry.ToolCallFromContext(ctx)
	i.mu.Lock()
	*i.active = call.CallID + ":" + call.ToolCallID
	i.mu.Unlock()
	defer func() {
		i.mu.Lock()
		*i.active = ""
		i.mu.Unlock()
	}()
	return execute(ctx, args)
}

// l4Subagent runs the TS subagent test with generateText or streamText as the
// outer and inner call and returns the span recorder and the `callId:toolCallId`
// the tool saw.
func l4Subagent(t *testing.T, stream bool) (*tracetest.SpanRecorder, string) {
	t.Helper()
	rec, tel := l4Run(t, nil)
	li := tel.Integrations[0]
	var mu sync.Mutex
	var active, captured string
	tel.IsEnabled, tel.FunctionID = telemetry.Bool(true), "weather-agent"
	tel.Integrations = []telemetry.TelemetryIntegration{li, l4ToolContext{mu: &mu, active: &active}}
	citySchema, err := schema.NewOrderedSchema([]byte(`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false}`))
	if err != nil {
		t.Fatal(err)
	}
	inner := func(city string) *testutil.MockLanguageModel {
		if stream {
			return l4StreamModel(provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "inner-id-0", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0)}},
				provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "Weather in " + city + ": sunny"}, l4StreamFinish(""))
		}
		model := l3Model()
		model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			text := "Weather in " + city + ": sunny"
			return &types.GenerateResult{Text: text, Content: []types.ContentPart{types.TextContent{Text: text}}, FinishReason: types.FinishReasonStop, Usage: l4Usage()}, nil
		}
		return model
	}
	research := types.Tool{Name: "researchTool", Parameters: citySchema,
		Execute: func(ctx context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			captured = active
			mu.Unlock()
			city := in["city"].(string)
			subTel := &telemetry.Options{IsEnabled: telemetry.Bool(true), FunctionID: "sub-agent-tokyo", Integrations: []telemetry.TelemetryIntegration{li}}
			if stream {
				res, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: inner(city), Prompt: "Weather for " + city, Telemetry: subTel, OnError: func(context.Context, error) {}})
				if err != nil {
					return nil, err
				}
				if err := res.ConsumeStream(); err != nil {
					return nil, err
				}
				return res.Text(), nil
			}
			res, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: inner(city), Prompt: "Weather for " + city, Telemetry: subTel})
			if err != nil {
				return nil, err
			}
			return res.Text, nil
		}}
	call := &types.ToolCall{ID: "call-1", ToolName: "researchTool", Arguments: map[string]interface{}{"city": "Tokyo"}, RawArguments: `{ "city": "Tokyo" }`}
	internal := &ai.InternalOptions{GenerateID: func() string { return "outer-test-id" }, GenerateCallID: func() string { return "outer-test-call-id" }}
	if stream {
		model := l4StreamModel(provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0)}},
			provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: call}, l4StreamFinish(""))
		l4Consume(t, ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, Tools: []types.Tool{research}, Internal: internal, OnError: func(context.Context, error) {}})
	} else {
		model := l3Model()
		model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{FinishReason: types.FinishReasonStop, Usage: l4Usage(), ToolCalls: []types.ToolCall{*call},
				Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call-1", ToolName: "researchTool", Arguments: call.Arguments}}}, nil
		}
		if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, Tools: []types.Tool{research}, Internal: internal,
			StopWhen: []ai.StopCondition{ai.IsStepCount(1)}}); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return rec, captured
}

// l4CheckSubagent asserts the span structure the two subagent cases share.
func l4CheckSubagent(t *testing.T, rec *tracetest.SpanRecorder, prefix string) {
	t.Helper()
	spans := rec.Started()
	var names []string
	for _, s := range spans {
		names = append(names, s.Name())
	}
	inner := prefix + ".doGenerate"
	if prefix == "ai.streamText" {
		inner = prefix + ".doStream"
	}
	if want := []string{prefix, inner, "ai.toolCall", prefix, inner}; !reflect.DeepEqual(names, want) {
		t.Fatalf("spans = %v, want %v", names, want)
	}
	if got := l4SpanAttr(spans[2].Attributes(), "ai.toolCall.name"); got != "researchTool" {
		t.Errorf("ai.toolCall.name = %v, want researchTool", got)
	}
	if got := l4SpanAttr(spans[3].Attributes(), "ai.telemetry.functionId"); got != "sub-agent-tokyo" {
		t.Errorf("inner ai.telemetry.functionId = %v, want sub-agent-tokyo", got)
	}
	if got := l4SpanAttr(spans[4].Attributes(), "ai.response.text"); got != "Weather in Tokyo: sunny" {
		t.Errorf("inner ai.response.text = %v, want %q", got, "Weather in Tokyo: sunny")
	}
}

func TestH4LegacySubagentGenerateTextSpans(t *testing.T) {
	rec, _ := l4Subagent(t, false)
	l4CheckSubagent(t, rec, "ai.generateText")
}

func TestH4LegacySubagentStreamTextSpans(t *testing.T) {
	rec, _ := l4Subagent(t, true)
	l4CheckSubagent(t, rec, "ai.streamText")
}

func TestToolCallContext(t *testing.T) {
	if _, ok := telemetry.ToolCallFromContext(context.Background()); ok {
		t.Fatal("a plain context carries a tool call")
	}
	ctx := telemetry.ContextWithToolCall(context.Background(), telemetry.ToolCall{CallID: "c", ToolCallID: "t"})
	if got, ok := telemetry.ToolCallFromContext(ctx); !ok || got.CallID != "c" || got.ToolCallID != "t" {
		t.Errorf("ToolCallFromContext = %+v, %v", got, ok)
	}
}
