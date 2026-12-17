package telemetry_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The integration cases of open-telemetry.test.ts: the SDK entry points run
// with an OpenTelemetry integration on a recording tracer.

func h3Run(t *testing.T) (*tracetest.SpanRecorder, *telemetry.Options) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return rec, &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{
		telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("test-tracer")})}}
}

func h3Attrs(s sdktrace.ReadOnlySpan) map[string]interface{} {
	out := map[string]interface{}{}
	for _, kv := range s.Attributes() {
		out[string(kv.Key)] = kv.Value.AsInterface()
	}
	return out
}

func h3Span(t *testing.T, rec *tracetest.SpanRecorder, name string) sdktrace.ReadOnlySpan {
	t.Helper()
	for _, s := range rec.Ended() {
		if s.Name() == name {
			return s
		}
	}
	t.Fatalf("no ended span %q (have %v)", name, h3Names(rec))
	return nil
}

func h3Names(rec *tracetest.SpanRecorder) []string {
	var out []string
	for _, s := range rec.Ended() {
		out = append(out, s.Name())
	}
	return out
}

func h3JSONOf(t *testing.T, v interface{}) interface{} {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("attribute is %T, not a string", v)
	}
	var out interface{}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("not JSON: %s", s)
	}
	return out
}

func h3Want(t *testing.T, raw string) interface{} {
	t.Helper()
	var out interface{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func h3Usage() types.Usage {
	in, out, total := int64(2), int64(1), int64(3)
	return types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total}
}

func h3TextModel(content []types.ContentPart) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		ProviderName: "openai.chat", ModelName: "gpt-4", StructuredSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			var text string
			for _, c := range content {
				if tc, ok := c.(types.TextContent); ok {
					text += tc.Text
				}
			}
			return &types.GenerateResult{Text: text, Content: content, FinishReason: types.FinishReasonStop, Usage: h3Usage()}, nil
		},
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > generateText integration > records system instructions on the chat span
func TestTSPortH3GenerateTextSystemInstructions(t *testing.T) {
	rec, tel := h3Run(t)
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: h3TextModel([]types.ContentPart{types.TextContent{Text: "Hello"}}),
		System: "You are helpful", Prompt: "Hello", Telemetry: tel})
	if err != nil {
		t.Fatal(err)
	}
	a := h3Attrs(h3Span(t, rec, "chat gpt-4"))
	if got := h3JSONOf(t, a["gen_ai.system_instructions"]); !reflect.DeepEqual(got, h3Want(t, `[{"content":"You are helpful","type":"text"}]`)) {
		t.Errorf("gen_ai.system_instructions = %v", a["gen_ai.system_instructions"])
	}
	if got := h3JSONOf(t, a["gen_ai.input.messages"]); !reflect.DeepEqual(got, h3Want(t, `[{"parts":[{"content":"Hello","type":"text"}],"role":"user"}]`)) {
		t.Errorf("gen_ai.input.messages = %v", a["gen_ai.input.messages"])
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > generateText integration > preserves allowed system messages in chat history order
func TestTSPortH3GenerateTextSystemMessagesInHistory(t *testing.T) {
	rec, tel := h3Run(t)
	user := func(s string) types.Message {
		return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: s}}}
	}
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: h3TextModel([]types.ContentPart{types.TextContent{Text: "Hello"}}),
		Messages:              []types.Message{user("First"), {Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "Apply this to the next request"}}}, user("Second")},
		AllowSystemInMessages: true, Telemetry: tel})
	if err != nil {
		t.Fatal(err)
	}
	a := h3Attrs(h3Span(t, rec, "chat gpt-4"))
	want := `[{"parts":[{"content":"First","type":"text"}],"role":"user"},{"parts":[{"content":"Apply this to the next request","type":"text"}],"role":"system"},{"parts":[{"content":"Second","type":"text"}],"role":"user"}]`
	if got := h3JSONOf(t, a["gen_ai.input.messages"]); !reflect.DeepEqual(got, h3Want(t, want)) {
		t.Errorf("gen_ai.input.messages = %v", a["gen_ai.input.messages"])
	}
	if v, ok := a["gen_ai.system_instructions"]; ok {
		t.Errorf("gen_ai.system_instructions = %v, want none", v)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > generateText integration > records output message parts in the order they were produced
func TestTSPortH3GenerateTextOutputPartOrder(t *testing.T) {
	rec, tel := h3Run(t)
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: h3TextModel([]types.ContentPart{
		types.TextContent{Text: "Summary of earlier work."}, types.ReasoningContent{Text: "I should answer."}, types.TextContent{Text: "The answer is 7."}}),
		Prompt: "Hello", Telemetry: tel})
	if err != nil {
		t.Fatal(err)
	}
	chat := h3JSONOf(t, h3Attrs(h3Span(t, rec, "chat gpt-4"))["gen_ai.output.messages"])
	root := h3JSONOf(t, h3Attrs(h3Span(t, rec, "invoke_agent gpt-4"))["gen_ai.output.messages"])
	if !reflect.DeepEqual(root, chat) {
		t.Errorf("root %v != chat %v", root, chat)
	}
	want := `[{"finish_reason":"stop","parts":[{"content":"Summary of earlier work.","type":"text"},{"content":"I should answer.","type":"reasoning"},{"content":"The answer is 7.","type":"text"}],"role":"assistant"}]`
	if !reflect.DeepEqual(chat, h3Want(t, want)) {
		t.Errorf("gen_ai.output.messages = %v", chat)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > generateText integration > records step output parts the same way as the next step input
func TestTSPortH3StepOutputMatchesNextStepInput(t *testing.T) {
	rec, tel := h3Run(t)
	var mu sync.Mutex
	calls := 0
	model := &testutil.MockLanguageModel{ProviderName: "openai.chat", ModelName: "gpt-4", ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 1 {
				content := []types.ContentPart{types.TextContent{Text: "Summary of earlier work."}, types.ReasoningContent{Text: "I should look this up."},
					types.TextContent{Text: "Looking it up now."}, types.ToolCallContent{ToolCallID: "call-1", ToolName: "lookup", Input: `{"id":7}`, Arguments: map[string]interface{}{"id": float64(7)}}}
				return &types.GenerateResult{Text: "Summary of earlier work.Looking it up now.", Content: content, FinishReason: types.FinishReasonToolCalls, Usage: h3Usage(),
					ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "lookup", Arguments: map[string]interface{}{"id": float64(7)}}}}, nil
			}
			return &types.GenerateResult{Text: "It is seven.", Content: []types.ContentPart{types.TextContent{Text: "It is seven."}}, FinishReason: types.FinishReasonStop, Usage: h3Usage()}, nil
		}}
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "Find 7", StopWhen: []ai.StopCondition{ai.IsStepCount(2)},
		Tools: []types.Tool{{Name: "lookup", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"id": map[string]interface{}{"type": "number"}}},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "seven", nil
			}}},
		Telemetry: tel})
	if err != nil {
		t.Fatal(err)
	}
	var chats []sdktrace.ReadOnlySpan
	for _, s := range rec.Ended() {
		if s.Name() == "chat gpt-4" {
			chats = append(chats, s)
		}
	}
	if len(chats) != 2 {
		t.Fatalf("chat spans = %d (%v)", len(chats), h3Names(rec))
	}
	firstOut := h3JSONOf(t, h3Attrs(chats[0])["gen_ai.output.messages"]).([]interface{})[0].(map[string]interface{})["parts"]
	var nextAssistant interface{}
	for _, m := range h3JSONOf(t, h3Attrs(chats[1])["gen_ai.input.messages"]).([]interface{}) {
		if m.(map[string]interface{})["role"] == "assistant" {
			nextAssistant = m.(map[string]interface{})["parts"]
			break
		}
	}
	if !reflect.DeepEqual(firstOut, nextAssistant) {
		t.Errorf("first output parts %v != next input assistant parts %v", firstOut, nextAssistant)
	}
	wantParts := `[{"content":"Summary of earlier work.","type":"text"},{"content":"I should look this up.","type":"reasoning"},{"content":"Looking it up now.","type":"text"},{"arguments":{"id":7},"id":"call-1","name":"lookup","type":"tool_call"}]`
	if !reflect.DeepEqual(firstOut, h3Want(t, wantParts)) {
		t.Errorf("first output parts = %v", firstOut)
	}
	wantRoot := `[{"finish_reason":"stop","parts":[{"content":"Summary of earlier work.","type":"text"},{"content":"I should look this up.","type":"reasoning"},{"content":"Looking it up now.","type":"text"},{"arguments":{"id":7},"id":"call-1","name":"lookup","type":"tool_call"},{"id":"call-1","response":"seven","type":"tool_call_response"},{"content":"It is seven.","type":"text"}],"role":"assistant"}]`
	if got := h3JSONOf(t, h3Attrs(h3Span(t, rec, "invoke_agent gpt-4"))["gen_ai.output.messages"]); !reflect.DeepEqual(got, h3Want(t, wantRoot)) {
		t.Errorf("root output = %v", got)
	}
}

type embedSpanSummary struct {
	Name      string
	Operation interface{}
	Tokens    interface{}
}

func h3EmbedSummary(rec *tracetest.SpanRecorder) []embedSpanSummary {
	var out []embedSpanSummary
	for _, s := range rec.Ended() {
		a := h3Attrs(s)
		out = append(out, embedSpanSummary{s.Name(), a["gen_ai.operation.name"], a["gen_ai.usage.input_tokens"]})
	}
	return out
}

func h3EmbedModel() *testutil.MockEmbeddingModel {
	return &testutil.MockEmbeddingModel{ProviderName: "openai", ModelName: "text-embedding-model", MaxBatchSize: 2}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > embed integration > reports usage only on the provider request span
func TestTSPortH3EmbedUsageOnProviderSpanOnly(t *testing.T) {
	rec, tel := h3Run(t)
	model := h3EmbedModel()
	model.DoEmbedFunc = func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
		return &types.EmbeddingResult{Embedding: []float64{0.1, 0.2, 0.3}, Usage: types.EmbeddingUsage{Tokens: 14}}, nil
	}
	if _, err := ai.Embed(context.Background(), ai.EmbedOptions{Model: model, Input: "sunny day at the beach", Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	want := []embedSpanSummary{
		{"embeddings text-embedding-model", "embeddings", int64(14)},
		{"embeddings text-embedding-model", "embeddings", nil},
	}
	if got := h3EmbedSummary(rec); !reflect.DeepEqual(got, want) {
		t.Errorf("spans = %+v, want %+v", got, want)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > embed integration > reports batched usage only on provider request spans
func TestTSPortH3EmbedManyBatchedUsage(t *testing.T) {
	rec, tel := h3Run(t)
	model := h3EmbedModel()
	model.DoEmbedManyFunc = func(_ context.Context, inputs []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
		embeddings := make([][]float64, len(inputs))
		for i := range inputs {
			embeddings[i] = []float64{0.1, 0.2, 0.3}
		}
		return &types.EmbeddingsResult{Embeddings: embeddings, Usage: types.EmbeddingUsage{Tokens: float64(len(inputs) * 14)}}, nil
	}
	if _, err := ai.EmbedMany(context.Background(), ai.EmbedManyOptions{Model: model, Inputs: []string{"sunny", "day", "beach"}, Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	want := []embedSpanSummary{
		{"embeddings text-embedding-model", "embeddings", int64(28)},
		{"embeddings text-embedding-model", "embeddings", int64(14)},
		{"embeddings text-embedding-model", "embeddings", nil},
	}
	if got := h3EmbedSummary(rec); !reflect.DeepEqual(got, want) {
		t.Errorf("spans = %+v, want %+v", got, want)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > embed integration > omits usage attributes when the provider does not return usage
func TestTSPortH3EmbedWithoutUsage(t *testing.T) {
	rec, tel := h3Run(t)
	model := h3EmbedModel()
	model.DoEmbedFunc = func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
		return &types.EmbeddingResult{Embedding: []float64{0.1, 0.2, 0.3}, Usage: types.EmbeddingUsage{Tokens: math.NaN()}}, nil
	}
	res, err := ai.Embed(context.Background(), ai.EmbedOptions{Model: model, Input: "sunny day at the beach", Telemetry: tel})
	if err != nil {
		t.Fatal(err)
	}
	if !math.IsNaN(res.Usage.Tokens) {
		t.Errorf("result.usage.tokens = %v, want NaN", res.Usage.Tokens)
	}
	if n := len(rec.Ended()); n != 2 {
		t.Fatalf("finished spans = %d, want 2", n)
	}
	for _, s := range rec.Ended() {
		if v, ok := h3Attrs(s)["gen_ai.usage.input_tokens"]; ok {
			t.Errorf("%s recorded gen_ai.usage.input_tokens = %v", s.Name(), v)
		}
	}
}

func h3ObjectInstructionAssertions(t *testing.T, rec *tracetest.SpanRecorder) {
	t.Helper()
	a := h3Attrs(h3Span(t, rec, "chat gpt-4"))
	if got := h3JSONOf(t, a["gen_ai.input.messages"]); !reflect.DeepEqual(got, h3Want(t, `[{"parts":[{"content":"Hello","type":"text"}],"role":"user"}]`)) {
		t.Errorf("gen_ai.input.messages = %v", a["gen_ai.input.messages"])
	}
	if got := h3JSONOf(t, a["gen_ai.system_instructions"]); !reflect.DeepEqual(got, h3Want(t, `[{"content":"Return a greeting","type":"text"}]`)) {
		t.Errorf("gen_ai.system_instructions = %v", a["gen_ai.system_instructions"])
	}
}

func h3AnswerSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"answer": map[string]interface{}{"type": "string"}}})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > object generation integrations > records generateObject instructions on the chat span
func TestTSPortH3GenerateObjectInstructions(t *testing.T) {
	rec, tel := h3Run(t)
	instructions := "Return a greeting"
	_, err := ai.GenerateObject(context.Background(), ai.GenerateObjectOptions{Model: h3TextModel([]types.ContentPart{types.TextContent{Text: `{"answer":"Hello"}`}}), //nolint:staticcheck // TS generateObject parity
		Instructions: &instructions, Prompt: "Hello", Schema: h3AnswerSchema(), Telemetry: tel})
	if err != nil {
		t.Fatal(err)
	}
	h3ObjectInstructionAssertions(t, rec)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > object generation integrations > records streamObject instructions on the chat span
func TestTSPortH3StreamObjectInstructions(t *testing.T) {
	rec, tel := h3Run(t)
	instructions := "Return a greeting"
	u := h3Usage()
	model := &testutil.MockLanguageModel{ProviderName: "openai.chat", ModelName: "gpt-4", StructuredSupport: true,
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: `{"answer":"Hello"}`},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u},
			}), nil
		}}
	res, err := ai.StreamObject(context.Background(), ai.StreamObjectOptions{Model: model, Instructions: &instructions, Prompt: "Hello", Schema: h3AnswerSchema(), Telemetry: tel}) //nolint:staticcheck // TS streamObject parity
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Object
	h3ObjectInstructionAssertions(t, rec)
}

type h3URLStream struct {
	*testutil.MockTextStream
	url string
}

func (s *h3URLStream) RequestURL() string { return s.url }

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > provider endpoint attributes > records the endpoint reported by a %s call without URL secrets
func TestTSPortH3EndpointWithoutURLSecrets(t *testing.T) {
	const secretURL = "https://user:password@model.example.test:8443/private?key=secret#fragment"
	secretPattern := regexp.MustCompile(`password|private|secret|fragment`)
	for _, mode := range []string{"generate", "stream", "generateObject", "streamObject"} {
		t.Run(mode, func(t *testing.T) {
			rec, tel := h3Run(t)
			tel.RecordInputs, tel.RecordOutputs = telemetry.Bool(false), telemetry.Bool(false)
			u := h3Usage()
			model := &testutil.MockLanguageModel{StructuredSupport: true,
				DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{Text: `{"value":"hello"}`, Content: []types.ContentPart{types.TextContent{Text: `{"value":"hello"}`}},
						FinishReason: types.FinishReasonStop, Usage: u, RequestURL: secretURL}, nil
				},
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					return &h3URLStream{MockTextStream: testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeText, Text: `{"value":"hello"}`},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u},
					}), url: secretURL}, nil
				}}
			var mu sync.Mutex
			var callEnd *ai.LanguageModelCallRequest
			onEnd := func(_ context.Context, e ai.LanguageModelCallEndEvent) {
				mu.Lock()
				callEnd = e.Request
				mu.Unlock()
			}
			objectSchema := schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}})
			var err error
			switch mode {
			case "generate":
				_, err = ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "hello", OnLanguageModelCallEnd: onEnd, Telemetry: tel})
			case "stream":
				var res *ai.StreamTextResult
				if res, err = ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "hello", OnLanguageModelCallEnd: onEnd, Telemetry: tel}); err == nil {
					err = res.ConsumeStream()
				}
			case "generateObject":
				_, err = ai.GenerateObject(context.Background(), ai.GenerateObjectOptions{Model: model, Prompt: "hello", Schema: objectSchema, Telemetry: tel}) //nolint:staticcheck // TS generateObject parity
			default:
				var res *ai.GenerateObjectResult
				if res, err = ai.StreamObject(context.Background(), ai.StreamObjectOptions{Model: model, Prompt: "hello", Schema: objectSchema, Telemetry: tel}); err == nil { //nolint:staticcheck // TS streamObject parity
					_ = res.Object
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			var chat sdktrace.ReadOnlySpan
			for _, s := range rec.Ended() {
				if strings.HasPrefix(s.Name(), "chat ") {
					chat = s
				}
			}
			if chat == nil {
				t.Fatalf("no chat span in %v", h3Names(rec))
			}
			a := h3Attrs(chat)
			if a["server.address"] != "model.example.test" || a["server.port"] != int64(8443) {
				t.Errorf("server.address = %v, server.port = %v", a["server.address"], a["server.port"])
			}
			raw, _ := json.Marshal(a)
			if secretPattern.Match(raw) {
				t.Errorf("chat span attributes leak the URL: %s", raw)
			}
			if mode == "generate" || mode == "stream" {
				mu.Lock()
				defer mu.Unlock()
				if callEnd == nil || callEnd.URL != "https://model.example.test:8443" {
					t.Errorf("onLanguageModelCallEnd request = %+v, want url https://model.example.test:8443", callEnd)
				}
			}
		})
	}
}

type h3DecisionModel struct {
	doDecide func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error)
}

func (m *h3DecisionModel) SpecificationVersion() string { return "v4" }
func (m *h3DecisionModel) Provider() string             { return "mock-provider" }
func (m *h3DecisionModel) ModelID() string              { return "mock-model-id" }
func (m *h3DecisionModel) SupportedQuestionTypes() []string {
	return []string{"choice", "score", "boolean", "box"}
}
func (m *h3DecisionModel) DoDecide(ctx context.Context, o provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	return m.doDecide(ctx, o)
}

func h3Prob(p float64) *float64 { return &p }

func h3DecideAnswers() map[string]provider.DecisionAnswer {
	return map[string]provider.DecisionAnswer{"refund": {Type: "boolean", Probability: h3Prob(0.9)}}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with decide > serializes decision image bytes with recordInputs=%s
func TestTSPortH3DecideImageBytes(t *testing.T) {
	for _, recordInputs := range []bool{true, false} {
		t.Run(map[bool]string{true: "true", false: "false"}[recordInputs], func(t *testing.T) {
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
			model := &h3DecisionModel{doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
				return &provider.DecisionResult{Answers: map[string]provider.DecisionAnswer{"visible": {Type: "boolean", Probability: h3Prob(0.9)}}}, nil
			}}
			_, err := ai.ExperimentalDecide(context.Background(), ai.DecideOptions{Model: model,
				State:     []provider.DecisionStatePart{{Type: "file", File: &types.FileContent{Data: []byte{0x89, 0x50, 0x4e, 0x47, 0xff, 0xff}, MediaType: "image/png"}}},
				Questions: map[string]provider.DecisionQuestion{"visible": {Type: "boolean", Instructions: "Is the product visible?"}},
				Telemetry: &ai.TelemetrySettings{IsEnabled: telemetry.Bool(true), RecordInputs: telemetry.Bool(recordInputs),
					Integrations: []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t"), ExperimentalDecision: true})}}})
			if err != nil {
				t.Fatal(err)
			}
			if len(rec.Ended()) != 2 {
				t.Fatalf("spans = %d, want 2", len(rec.Ended()))
			}
			for _, s := range rec.Ended() {
				v, ok := h3Attrs(s)["ai.decision.state"]
				if recordInputs {
					if !ok || v != `[{"type":"file","mediaType":"image/png","data":"iVBOR///"}]` {
						t.Errorf("%s ai.decision.state = %v (present %v)", s.Name(), v, ok)
					}
				} else if ok {
					t.Errorf("%s recorded ai.decision.state = %v", s.Name(), v)
				}
			}
		})
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with decide > creates decision spans through the %s API
func TestTSPortH3DecideSpansBothAPIs(t *testing.T) {
	for _, api := range []string{"current", "deprecated"} {
		t.Run(api, func(t *testing.T) {
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
			in, out := 12, 2
			model := &h3DecisionModel{doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
				return &provider.DecisionResult{Answers: h3DecideAnswers(), Usage: &provider.DecisionUsage{InputTokens: &in, OutputTokens: &out},
					Response: &provider.DecisionResponseInfo{ID: "test-response-id", ModelID: "mock-model-resolved"}}, nil
			}}
			opts := telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t")}
			if api == "current" {
				opts.ExperimentalDecision = true
			} else {
				opts.ExperimentalEvaluation = true //nolint:staticcheck // TS experimental_evaluation parity
			}
			_, err := ai.ExperimentalDecide(context.Background(), ai.DecideOptions{Model: model, State: map[string]interface{}{"message": "Please refund me"},
				Questions: map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?"}},
				Telemetry: &ai.TelemetrySettings{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(opts)}}})
			if err != nil {
				t.Fatal(err)
			}
			var started []sdktrace.ReadOnlySpan
			for _, s := range rec.Started() {
				started = append(started, s)
			}
			if len(started) != 2 {
				t.Fatalf("spans = %d, want 2", len(started))
			}
			common := map[string]interface{}{
				"gen_ai.operation.name": "decide", "gen_ai.provider.name": "mock-provider", "gen_ai.request.model": "mock-model-id",
				"ai.decision.answers": `{"refund":{"type":"boolean","probability":0.9}}`}
			root := map[string]interface{}{"ai.decision.state": `{"message":"Please refund me"}`}
			nested := map[string]interface{}{"ai.decision.state": `[{"type":"json","value":{"message":"Please refund me"}}]`,
				"gen_ai.response.id": "test-response-id", "gen_ai.response.model": "mock-model-resolved", "gen_ai.usage.input_tokens": int64(12), "gen_ai.usage.output_tokens": int64(2)}
			for i, extra := range []map[string]interface{}{root, nested} {
				s := started[i]
				if s.Name() != "decide mock-model-id" || s.EndTime().IsZero() {
					t.Errorf("span %d = %s ended=%v", i, s.Name(), !s.EndTime().IsZero())
				}
				want := map[string]interface{}{}
				for k, v := range common {
					want[k] = v
				}
				for k, v := range extra {
					want[k] = v
				}
				got := h3Attrs(s)
				for k, w := range want {
					g := got[k]
					if gs, ok := g.(string); ok {
						if ws, ok := w.(string); ok && strings.HasPrefix(ws, "{") || ok && strings.HasPrefix(ws, "[") {
							if !reflect.DeepEqual(h3JSONOf(t, gs), h3Want(t, ws)) {
								t.Errorf("span %d %s = %v, want %v", i, k, gs, ws)
							}
							continue
						}
					}
					if g != w {
						t.Errorf("span %d %s = %v, want %v", i, k, g, w)
					}
				}
				if i == 0 {
					for _, k := range []string{"gen_ai.response.id", "gen_ai.usage.input_tokens"} {
						if _, ok := got[k]; ok {
							t.Errorf("root span has %s", k)
						}
					}
				}
			}
		})
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with decide > ends both spans with error status when decision fails
func TestTSPortH3DecideFailureEndsBothSpans(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	boom := errors.New("decision failed")
	model := &h3DecisionModel{doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
		return nil, boom
	}}
	zero := 0
	_, err := ai.ExperimentalDecide(context.Background(), ai.DecideOptions{Model: model, State: "Please refund me", MaxRetries: &zero,
		Questions: map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?"}},
		Telemetry: &ai.TelemetrySettings{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t")})}}})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the model error", err)
	}
	if len(rec.Ended()) != 2 {
		t.Fatalf("spans = %d, want 2", len(rec.Ended()))
	}
	for _, s := range rec.Ended() {
		if st := s.Status(); st.Code != codes.Error || st.Description != "decision failed" {
			t.Errorf("%s status = %+v", s.Name(), st)
		}
		if n := len(s.Events()); n != 1 || s.Events()[0].Name != "exception" {
			t.Errorf("%s events = %d, want 1 exception", s.Name(), n)
		}
	}
}

type h3SpanRow struct {
	Name   string
	Ended  bool
	Status codes.Code
}

func h3Rows(rec *tracetest.SpanRecorder) []h3SpanRow {
	var out []h3SpanRow
	for _, s := range rec.Started() {
		row := h3SpanRow{Name: s.Name()}
		for _, e := range rec.Ended() {
			if e.SpanContext().SpanID() == s.SpanContext().SpanID() {
				row.Ended, row.Status = true, e.Status().Code
			}
		}
		out = append(out, row)
	}
	return out
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > steering interrupt > ends the span of the model call that an interrupt cancels in %s
func TestTSPortH3SteeringInterruptEndsCancelledCallSpan(t *testing.T) {
	for _, mode := range []string{"generateText", "streamText"} {
		t.Run(mode, func(t *testing.T) {
			rec, tel := h3Run(t)
			steering := ai.NewSteering()
			u := h3Usage()
			var mu sync.Mutex
			generateCalls, streamCalls := 0, 0
			interruptAndWait := func(ctx context.Context) error {
				steering.Steer("Use Paris, Texas instead.", ai.WithSteerInterrupt())
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(30 * time.Second): // watchdog: the interrupt must cancel the call
					return errors.New("the interrupt did not cancel the model call")
				}
			}
			model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
				DoGenerateFunc: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
					mu.Lock()
					generateCalls++
					first := generateCalls == 1
					mu.Unlock()
					if first {
						return nil, interruptAndWait(ctx)
					}
					return &types.GenerateResult{Text: "It is sunny.", Content: []types.ContentPart{types.TextContent{Text: "It is sunny."}}, FinishReason: types.FinishReasonStop, Usage: u}, nil
				},
				DoStreamFunc: func(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
					mu.Lock()
					streamCalls++
					first := streamCalls == 1
					mu.Unlock()
					if first {
						return nil, interruptAndWait(ctx)
					}
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeText, Text: "It is sunny."},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u},
					}), nil
				}}
			var err error
			if mode == "generateText" {
				_, err = ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "What is the weather in Paris?", ExperimentalSteering: steering, Telemetry: tel})
			} else {
				var res *ai.StreamTextResult
				if res, err = ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "What is the weather in Paris?", ExperimentalSteering: steering, Telemetry: tel}); err == nil {
					err = res.ConsumeStream()
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			want := []h3SpanRow{
				{"invoke_agent mock-model-id", true, codes.Unset},
				{"step 1", true, codes.Unset},
				{"chat mock-model-id", true, codes.Error},
				{"chat mock-model-id", true, codes.Unset},
			}
			if got := h3Rows(rec); !reflect.DeepEqual(got, want) {
				t.Errorf("spans = %+v, want %+v", got, want)
			}
		})
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > stream errors > records and exports streamText spans when the provider stream errors
func TestTSPortH3StreamErrorRecordsSpans(t *testing.T) {
	rec, tel := h3Run(t)
	u := h3Usage()
	_ = u
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return &h3FailingStream{chunks: []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "Hello"}}, err: errors.New("socket closed")}, nil
		}}
	res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, OnError: func(context.Context, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.ConsumeStream()
	root, step, chat := h3Span(t, rec, "invoke_agent mock-model-id"), h3Span(t, rec, "step 1"), h3Span(t, rec, "chat mock-model-id")
	for _, s := range []sdktrace.ReadOnlySpan{root, step, chat} {
		if s.Status().Code != codes.Error {
			t.Errorf("%s status = %+v, want error", s.Name(), s.Status())
		}
		found := false
		for _, e := range s.Events() {
			found = found || e.Name == "exception"
		}
		if !found {
			t.Errorf("%s has no exception event", s.Name())
		}
	}
	if step.Parent().SpanID() != root.SpanContext().SpanID() || chat.Parent().SpanID() != step.SpanContext().SpanID() {
		t.Errorf("hierarchy: step parent %v, chat parent %v", step.Parent().SpanID(), chat.Parent().SpanID())
	}
}

type h3FailingStream struct {
	chunks []provider.StreamChunk
	err    error
	i      int
}

func (s *h3FailingStream) Next() (*provider.StreamChunk, error) {
	if s.i < len(s.chunks) {
		s.i++
		return &s.chunks[s.i-1], nil
	}
	return nil, s.err
}
func (s *h3FailingStream) Read(p []byte) (int, error) { return 0, s.err }
func (s *h3FailingStream) Close() error               { return nil }
func (s *h3FailingStream) Err() error                 { return s.err }

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > abort > closes streamText spans when AbortController aborts the stream
func TestTSPortH3AbortClosesStreamSpans(t *testing.T) {
	rec, tel := h3Run(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			// the abort happens when the stream is read past "Hello": the
			// TS mock calls abortController.abort() and then errors the stream
			return &l4AbortStream{chunks: []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "Hello"}}, abort: cancel, err: context.Canceled}, nil
		}}
	res, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, OnError: func(context.Context, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.ConsumeStream()
	// TS asserts the names and that every span ended; its onAbort ends them
	// with a plain end() and sets no status, so each status stays Unset (an
	// error status would mean the abort took the error path).
	want := []h3SpanRow{
		{Name: "invoke_agent mock-model-id", Ended: true, Status: codes.Unset},
		{Name: "step 1", Ended: true, Status: codes.Unset},
		{Name: "chat mock-model-id", Ended: true, Status: codes.Unset},
	}
	got := h3Rows(rec)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spans = %+v, want %+v", got, want)
	}
}
