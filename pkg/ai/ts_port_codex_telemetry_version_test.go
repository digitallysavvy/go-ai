package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Second port of the TS case packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > includes the SDK version with allowlisted context on every tracing span
// (its directive is on TestTSPortNaportsDiagnosticMessagesCarryVersionAndAllowlistedContext, ts_port_naports_diag_version_test.go).
func TestTSPortCodexTelemetryVersionAndContext(t *testing.T) {
	messages := codexTelemetryMessages(t,
		telemetry.DiagnosticEventOnStart, telemetry.DiagnosticEventOnStepStart,
		telemetry.DiagnosticEventOnLanguageModelCallStart, telemetry.DiagnosticEventOnToolExecutionStart,
		telemetry.DiagnosticEventOnEmbedStart, telemetry.DiagnosticEventOnRerankStart,
		telemetry.DiagnosticEventOnDecideStart, telemetry.DiagnosticEventOnExtractStart,
	)
	wantRuntime := map[string]interface{}{"requestId": "request-1"}
	wantTool := map[string]interface{}{"tenantId": "tenant-1"}
	wantTools := map[string]interface{}{"weather": wantTool}
	runtimeContext := map[string]interface{}{"requestId": "request-1", "accessToken": codexTelemetryFakeSecret("secret-", "token")}
	toolsContext := map[string]interface{}{"weather": map[string]interface{}{"tenantId": "tenant-1", "apiKey": codexTelemetryFakeSecret("secret-", "key")}}
	settings := &telemetry.Options{IncludeRuntimeContext: map[string]bool{"requestId": true}}
	textSettings := &telemetry.Options{
		IncludeRuntimeContext: settings.IncludeRuntimeContext,
		IncludeToolsContext:   map[string]map[string]bool{"weather": {"tenantId": true}},
	}
	stringProperty := map[string]interface{}{"type": "string"}
	tools := []types.Tool{{
		Name:       "weather",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": stringProperty}, "required": []string{"city"}},
		ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{
			"tenantId": stringProperty, "apiKey": stringProperty,
		}, "required": []string{"tenantId", "apiKey"}}),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "sunny", nil
		},
	}}
	generateTool := types.ToolCall{ID: "generate-weather-call", ToolName: "weather", Arguments: map[string]interface{}{"city": "Berlin"}}
	streamTool := types.ToolCall{ID: "stream-weather-call", ToolName: "weather", Arguments: map[string]interface{}{"city": "Berlin"}}
	in, out := int64(3), int64(1)
	usage := types.Usage{
		InputTokens: &in, OutputTokens: &out, InputDetails: &types.InputTokenDetails{NoCacheTokens: &in},
		OutputDetails: &types.OutputTokenDetails{TextTokens: &out},
	}
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{ToolCalls: []types.ToolCall{generateTool}, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool_calls", Usage: usage}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeStreamStart},
				{Type: provider.ChunkTypeToolCall, ToolCall: &streamTool},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool_calls", Usage: &usage},
			}), nil
		},
	}
	if _, err := GenerateText(t.Context(), GenerateTextOptions{Model: model, Prompt: "What is the weather?", Tools: tools, ToolsContext: toolsContext,
		RuntimeContext: runtimeContext, Telemetry: textSettings, StopWhen: []StopCondition{StepCountIs(1)}}); err != nil {
		t.Fatal(err)
	}
	stream, err := StreamText(t.Context(), StreamTextOptions{Model: model, Prompt: "What is the weather?", Tools: tools, ToolsContext: toolsContext,
		RuntimeContext: runtimeContext, Telemetry: textSettings, StopWhen: []StopCondition{StepCountIs(1)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	embedding := &testutil.MockEmbeddingModel{
		DoEmbedFunc: func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
			return &types.EmbeddingResult{Embedding: []float64{0.1, 0.2, 0.3}, Usage: types.EmbeddingUsage{Tokens: 10}}, nil
		},
		DoEmbedManyFunc: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			return &types.EmbeddingsResult{Embeddings: [][]float64{{0.1, 0.2, 0.3}, {0.1, 0.2, 0.3}}, Usage: types.EmbeddingUsage{Tokens: 10}}, nil
		},
	}
	if _, err := Embed(t.Context(), EmbedOptions{Model: embedding, Input: "sunny day at the beach", RuntimeContext: runtimeContext, ExperimentalTelemetry: settings}); err != nil {
		t.Fatal(err)
	}
	if _, err := EmbedMany(t.Context(), EmbedManyOptions{Model: embedding, Inputs: []string{"sunny day at the beach", "rainy day in the city"},
		RuntimeContext: runtimeContext, ExperimentalTelemetry: settings}); err != nil {
		t.Fatal(err)
	}
	reranking := &testutil.MockRerankingModel{DoRerankFunc: func(context.Context, *provider.RerankOptions) (*types.RerankResult, error) {
		return &types.RerankResult{Ranking: []types.RerankItem{{Index: 0, RelevanceScore: 0.9}}}, nil
	}}
	if _, err := Rerank(t.Context(), RerankOptions{Model: reranking, Documents: []string{"sunny day at the beach"}, Query: "weather",
		RuntimeContext: runtimeContext, ExperimentalTelemetry: settings}); err != nil {
		t.Fatal(err)
	}
	codexTelemetryDecide(t, settings, runtimeContext)
	extract := codexTelemetryExtractOptions()
	extract.ExperimentalTelemetry, extract.RuntimeContext = settings, runtimeContext
	if _, err := ExperimentalExtract(t.Context(), extract); err != nil {
		t.Fatal(err)
	}

	starts := map[string]int{}
	var executionContexts []map[string]interface{}
	for _, m := range messages() {
		if m.AIVersion != sdkversion.Version {
			t.Errorf("%s SDK version = %q, want %q", m.Type, m.AIVersion, sdkversion.Version)
		}
		key, version := string(m.Type), m.AIVersion
		var runtime interface{}
		switch event := m.Event.(type) {
		case telemetry.TelemetryStartEvent:
			key, version, runtime = event.OperationType, event.AIVersion, event.RuntimeContext
			if (key == "ai.generateText" || key == "ai.streamText") && !reflect.DeepEqual(event.ToolsContext, wantTools) {
				t.Errorf("%s tools context should contain only weather.tenantId", key)
			}
		case EmbedOnStartEvent:
			runtime = event.RuntimeContext
		case RerankOnStartEvent:
			runtime = event.RuntimeContext
		case telemetry.DecideStartEvent:
			version, runtime = event.AIVersion, event.RuntimeContext
		case telemetry.ExtractStartEvent:
			version, runtime = event.AIVersion, event.RuntimeContext
		case telemetry.EmbeddingModelCallStartEvent:
			if event.AIVersion != sdkversion.Version {
				t.Error("embedding model call start must carry the SDK version")
			}
			continue
		case telemetry.RerankingModelCallStartEvent:
			if event.AIVersion != sdkversion.Version {
				t.Error("reranking model call start must carry the SDK version")
			}
			continue
		case telemetry.TelemetryStepStartEvent:
			version = event.AIVersion
		case telemetry.LanguageModelCallStartEvent:
			version = event.AIVersion
		case telemetry.TelemetryToolCallStartEvent:
			version = event.AIVersion
			executionContexts = append(executionContexts, event.ToolContext)
		default:
			t.Errorf("unexpected %s start payload %T", m.Type, m.Event)
		}
		starts[key]++
		if version != sdkversion.Version {
			t.Errorf("%s event version = %q, want %q", key, version, sdkversion.Version)
		}
		switch m.Type {
		case telemetry.DiagnosticEventOnStart, telemetry.DiagnosticEventOnEmbedStart, telemetry.DiagnosticEventOnRerankStart,
			telemetry.DiagnosticEventOnDecideStart, telemetry.DiagnosticEventOnExtractStart:
			if !reflect.DeepEqual(runtime, wantRuntime) {
				t.Errorf("%s runtime context should contain only requestId", key)
			}
		}
	}
	for _, name := range []string{"ai.generateText", "ai.streamText", "ai.embed", "ai.embedMany", "ai.rerank",
		"onStepStart", "onLanguageModelCallStart", "onToolExecutionStart", "experimental_onDecideStart", "experimental_onExtractStart"} {
		if starts[name] == 0 {
			t.Errorf("no %s start was published", name)
		}
	}
	if !reflect.DeepEqual(executionContexts, []map[string]interface{}{wantTool, wantTool}) {
		t.Error("both tool executions must publish only tenantId")
	}
}
