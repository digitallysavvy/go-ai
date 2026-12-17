package telemetry_test

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The "should not record telemetry inputs / outputs when disabled" rows of
// legacy-open-telemetry.test.ts. TS snapshots the whole span list; here every
// attribute of every span must be in the snapshot, with its value, and every
// snapshot attribute must be present. Left out of the comparison are the
// attributes that TS fills from a test clock or its own test user agent
// (ai.request.headers.user-agent, ai.stream.msToFirstChunk,
// ai.response.msToFirstChunk, ai.response.msToFinish,
// ai.response.avgOutputTokensPerSecond) and the span events.

type l3Attrs map[string]interface{}

var l3Clock = map[string]bool{"ai.request.headers.user-agent": true, "ai.stream.msToFirstChunk": true, "ai.response.msToFirstChunk": true,
	"ai.response.msToFinish": true, "ai.response.avgOutputTokensPerSecond": true}

func l3Run(t *testing.T) (*tracetest.SpanRecorder, *telemetry.Options) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return rec, &telemetry.Options{IsEnabled: telemetry.Bool(true), RecordInputs: telemetry.Bool(false), RecordOutputs: telemetry.Bool(false),
		Integrations: []telemetry.TelemetryIntegration{telemetry.NewLegacyOpenTelemetry(telemetry.LegacyOpenTelemetryOptions{Tracer: tp.Tracer("t")})}}
}

func l3Check(t *testing.T, rec *tracetest.SpanRecorder, want []struct {
	Name  string
	Attrs l3Attrs
}) {
	t.Helper()
	spans := rec.Ended()
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].StartTime().Before(spans[j].StartTime()) })
	if len(spans) != len(want) {
		var names []string
		for _, s := range spans {
			names = append(names, s.Name())
		}
		t.Fatalf("spans = %v, want %d", names, len(want))
	}
	for i, w := range want {
		s := spans[i]
		if s.Name() != w.Name {
			t.Errorf("span %d = %s, want %s", i, s.Name(), w.Name)
			continue
		}
		got := map[string]interface{}{}
		for _, kv := range s.Attributes() {
			if !l3Clock[string(kv.Key)] {
				got[string(kv.Key)] = kv.Value.AsInterface()
			}
		}
		for k, v := range w.Attrs {
			if sl, ok := v.([]string); ok {
				v = sl
			}
			if !reflect.DeepEqual(got[k], v) {
				t.Errorf("%s: %s = %#v, want %#v", w.Name, k, got[k], v)
			}
			delete(got, k)
		}
		for k, v := range got {
			t.Errorf("%s: unexpected attribute %s = %#v (recordInputs and recordOutputs are false)", w.Name, k, v)
		}
	}
}

func l3Model() *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", ToolSupport: true, StructuredSupport: true}
}

func l3Usage() types.Usage {
	in, out, total := int64(3), int64(10), int64(13)
	return types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total,
		InputDetails: &types.InputTokenDetails{NoCacheTokens: &in}, OutputDetails: &types.OutputTokenDetails{TextTokens: &out}}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateText > should not record telemetry inputs / outputs when disabled
func TestTSPortL3PrivateGenerateText(t *testing.T) {
	rec, tel := l3Run(t)
	model := l3Model()
	calls := 0
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		calls++
		if calls > 1 {
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop, Usage: l3Usage()}, nil
		}
		return &types.GenerateResult{FinishReason: types.FinishReasonStop, Usage: l3Usage(),
			ToolCalls:        []types.ToolCall{{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}}},
			ResponseMetadata: &types.ResponseMetadata{ID: "test-id", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0)}}, nil
	}
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "test-input", Telemetry: tel,
		StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		Tools: []types.Tool{{Name: "tool1", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "result1", nil
			}}}})
	if err != nil {
		t.Fatal(err)
	}
	usage := l3Attrs{"ai.usage.inputTokenDetails.noCacheTokens": int64(3), "ai.usage.inputTokens": int64(3), "ai.usage.outputTokenDetails.textTokens": int64(10),
		"ai.usage.outputTokens": int64(10), "ai.usage.totalTokens": int64(13)}
	merge := func(base l3Attrs) l3Attrs {
		for k, v := range usage {
			base[k] = v
		}
		return base
	}
	l3Check(t, rec, []struct {
		Name  string
		Attrs l3Attrs
	}{
		{"ai.generateText", merge(l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.generateText",
			"ai.response.finishReason": "stop", "ai.settings.maxRetries": int64(2), "operation.name": "ai.generateText"})},
		{"ai.generateText.doGenerate", merge(l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.generateText.doGenerate",
			"ai.response.finishReason": "stop", "ai.response.id": "test-id", "ai.response.model": "mock-model-id", "ai.response.timestamp": "1970-01-01T00:00:00.000Z",
			"ai.settings.maxRetries": int64(2), "gen_ai.request.model": "mock-model-id", "gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.response.id": "test-id",
			"gen_ai.response.model": "mock-model-id", "gen_ai.system": "mock-provider", "gen_ai.usage.input_tokens": int64(3), "gen_ai.usage.output_tokens": int64(10),
			"operation.name": "ai.generateText.doGenerate"})},
		{"ai.toolCall", l3Attrs{"ai.operationId": "ai.toolCall", "ai.toolCall.id": "call-1", "ai.toolCall.name": "tool1", "operation.name": "ai.toolCall"}},
	})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with embed > should not record telemetry inputs / outputs when disabled
func TestTSPortL3PrivateEmbed(t *testing.T) {
	rec, tel := l3Run(t)
	model := &testutil.MockEmbeddingModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoEmbedFunc: func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
			return &types.EmbeddingResult{Embedding: []float64{0.1, 0.2, 0.3}, Usage: types.EmbeddingUsage{Tokens: 10}}, nil
		}}
	if _, err := ai.Embed(context.Background(), ai.EmbedOptions{Model: model, Input: "sunny day at the beach", Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	common := func(op string) l3Attrs {
		return l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": op, "ai.settings.maxRetries": int64(2), "ai.usage.tokens": int64(10), "operation.name": op}
	}
	l3Check(t, rec, []struct {
		Name  string
		Attrs l3Attrs
	}{{"ai.embed", common("ai.embed")}, {"ai.embed.doEmbed", common("ai.embed.doEmbed")}})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with embedMany > should not record telemetry inputs / outputs when disabled
func TestTSPortL3PrivateEmbedMany(t *testing.T) {
	rec, tel := l3Run(t)
	model := &testutil.MockEmbeddingModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoEmbedManyFunc: func(_ context.Context, in []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			e := make([][]float64, len(in))
			for i := range in {
				e[i] = []float64{0.1, 0.2, 0.3}
			}
			return &types.EmbeddingsResult{Embeddings: e, Usage: types.EmbeddingUsage{Tokens: 10}}, nil
		}}
	if _, err := ai.EmbedMany(context.Background(), ai.EmbedManyOptions{Model: model, Inputs: []string{"sunny day at the beach", "rainy afternoon in the city", "snowy night in the mountains"}, Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	common := func(op string) l3Attrs {
		return l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": op, "ai.settings.maxRetries": int64(2), "ai.usage.tokens": int64(10), "operation.name": op}
	}
	l3Check(t, rec, []struct {
		Name  string
		Attrs l3Attrs
	}{{"ai.embedMany", common("ai.embedMany")}, {"ai.embedMany.doEmbed", common("ai.embedMany.doEmbed")}})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with rerank > should not record telemetry inputs / outputs when disabled
func TestTSPortL3PrivateRerank(t *testing.T) {
	rec, tel := l3Run(t)
	model := &testutil.MockRerankingModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoRerankFunc: func(context.Context, *provider.RerankOptions) (*types.RerankResult, error) {
			return &types.RerankResult{Ranking: []types.RerankItem{{Index: 1, RelevanceScore: 0.9}, {Index: 0, RelevanceScore: 0.5}, {Index: 2, RelevanceScore: 0.1}}}, nil
		}}
	three := 3
	if _, err := ai.Rerank(context.Background(), ai.RerankOptions{Model: model, Query: "rainy day", TopN: &three, Telemetry: tel,
		Documents: []string{"sunny day at the beach", "rainy day in the city", "cloudy day in the mountains"}}); err != nil {
		t.Fatal(err)
	}
	l3Check(t, rec, []struct {
		Name  string
		Attrs l3Attrs
	}{
		{"ai.rerank", l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.rerank", "ai.settings.maxRetries": int64(2), "operation.name": "ai.rerank"}},
		{"ai.rerank.doRerank", l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.rerank.doRerank", "ai.ranking.type": "text",
			"ai.settings.maxRetries": int64(2), "operation.name": "ai.rerank.doRerank"}},
	})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateObject > should not record telemetry inputs / outputs when disabled
func TestTSPortL3PrivateGenerateObject(t *testing.T) {
	rec, tel := l3Run(t)
	model := l3Model()
	in, out, total := int64(10), int64(20), int64(30)
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{Text: `{ "content": "Hello, world!" }`, Content: []types.ContentPart{types.TextContent{Text: `{ "content": "Hello, world!" }`}},
			FinishReason: types.FinishReasonStop, Usage: types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total},
			ResponseMetadata: &types.ResponseMetadata{ID: "test-id-from-model", ModelID: "test-response-model-id", Timestamp: time.UnixMilli(10000)}}, nil
	}
	_, err := ai.GenerateObject(context.Background(), ai.GenerateObjectOptions{Model: model, Prompt: "prompt", Telemetry: tel, //nolint:staticcheck // TS generateObject parity
		Schema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"content": map[string]interface{}{"type": "string"}}})})
	if err != nil {
		t.Fatal(err)
	}
	usage := l3Attrs{"ai.usage.inputTokens": int64(10), "ai.usage.outputTokens": int64(20), "ai.usage.totalTokens": int64(30)}
	merge := func(base l3Attrs) l3Attrs {
		for k, v := range usage {
			base[k] = v
		}
		return base
	}
	l3Check(t, rec, []struct {
		Name  string
		Attrs l3Attrs
	}{
		{"ai.generateObject", merge(l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.generateObject", "ai.response.finishReason": "stop",
			"ai.settings.maxRetries": int64(2), "ai.settings.output": "object", "operation.name": "ai.generateObject"})},
		{"ai.generateObject.doGenerate", merge(l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.generateObject.doGenerate",
			"ai.response.finishReason": "stop", "ai.response.id": "test-id-from-model", "ai.response.model": "test-response-model-id", "ai.response.timestamp": "1970-01-01T00:00:10.000Z",
			"ai.settings.maxRetries": int64(2), "gen_ai.request.model": "mock-model-id", "gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.response.id": "test-id-from-model",
			"gen_ai.response.model": "test-response-model-id", "gen_ai.system": "mock-provider", "gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20),
			"operation.name": "ai.generateObject.doGenerate"})},
	})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText > should not record telemetry inputs / outputs when disabled
func TestTSPortL3PrivateStreamText(t *testing.T) {
	rec, tel := l3Run(t)
	model := l3Model()
	u := l3Usage()
	calls := 0
	model.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		calls++
		meta := provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0)}}
		if calls == 1 {
			return testutil.NewMockTextStream([]provider.StreamChunk{meta,
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u}}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{meta, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u}}), nil
	}
	res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
		Tools: []types.Tool{{Name: "tool1", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}},
			Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
				return in["value"].(string) + "-result", nil
			}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := res.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	usage := l3Attrs{"ai.usage.inputTokenDetails.noCacheTokens": int64(3), "ai.usage.inputTokens": int64(3), "ai.usage.outputTokenDetails.textTokens": int64(10),
		"ai.usage.outputTokens": int64(10), "ai.usage.totalTokens": int64(13)}
	merge := func(base l3Attrs) l3Attrs {
		for k, v := range usage {
			base[k] = v
		}
		return base
	}
	l3Check(t, rec, []struct {
		Name  string
		Attrs l3Attrs
	}{
		{"ai.streamText", merge(l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.streamText", "ai.response.finishReason": "stop",
			"ai.settings.maxRetries": int64(2), "operation.name": "ai.streamText"})},
		{"ai.streamText.doStream", merge(l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.streamText.doStream", "ai.response.finishReason": "stop",
			"ai.response.id": "id-0", "ai.response.model": "mock-model-id", "ai.response.timestamp": "1970-01-01T00:00:00.000Z", "ai.settings.maxRetries": int64(2),
			"gen_ai.request.model": "mock-model-id", "gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.response.id": "id-0", "gen_ai.response.model": "mock-model-id",
			"gen_ai.system": "mock-provider", "gen_ai.usage.input_tokens": int64(3), "gen_ai.usage.output_tokens": int64(10), "operation.name": "ai.streamText.doStream"})},
		{"ai.toolCall", l3Attrs{"ai.operationId": "ai.toolCall", "ai.toolCall.id": "call-1", "ai.toolCall.name": "tool1", "operation.name": "ai.toolCall"}},
	})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamObject > should not record telemetry inputs / outputs when disabled
func TestTSPortL3PrivateStreamObject(t *testing.T) {
	rec, tel := l3Run(t)
	model := l3Model()
	u := l3Usage()
	model.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0)}},
			{Type: provider.ChunkTypeText, Text: `{"content":"Hello, world!"}`},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u}}), nil
	}
	res, err := ai.StreamObject(context.Background(), ai.StreamObjectOptions{Model: model, Prompt: "prompt", Telemetry: tel, //nolint:staticcheck // TS streamObject parity
		Schema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"content": map[string]interface{}{"type": "string"}}})})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Object
	usage := l3Attrs{"ai.usage.inputTokens": int64(3), "ai.usage.outputTokens": int64(10), "ai.usage.totalTokens": int64(13)}
	merge := func(base l3Attrs) l3Attrs {
		for k, v := range usage {
			base[k] = v
		}
		return base
	}
	l3Check(t, rec, []struct {
		Name  string
		Attrs l3Attrs
	}{
		{"ai.streamObject", merge(l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.streamObject", "ai.response.finishReason": "stop",
			"ai.settings.maxRetries": int64(2), "ai.settings.output": "object", "operation.name": "ai.streamObject"})},
		{"ai.streamObject.doStream", merge(l3Attrs{"ai.model.id": "mock-model-id", "ai.model.provider": "mock-provider", "ai.operationId": "ai.streamObject.doStream", "ai.response.finishReason": "stop",
			"ai.response.id": "id-0", "ai.response.model": "mock-model-id", "ai.response.timestamp": "1970-01-01T00:00:00.000Z", "ai.settings.maxRetries": int64(2),
			"gen_ai.request.model": "mock-model-id", "gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.response.id": "id-0", "gen_ai.response.model": "mock-model-id",
			"gen_ai.system": "mock-provider", "gen_ai.usage.input_tokens": int64(3), "gen_ai.usage.output_tokens": int64(10), "operation.name": "ai.streamObject.doStream"})},
	})
}
