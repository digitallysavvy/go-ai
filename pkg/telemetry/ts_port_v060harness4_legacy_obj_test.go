package telemetry_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// l4ContentSchema is z.object({content: z.string()}) in the key order zod
// writes, which ai.schema keeps.
func l4ContentSchema(t *testing.T) *schema.OrderedSchema {
	t.Helper()
	s, err := schema.NewOrderedSchema([]byte(`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"content":{"type":"string"}},"required":["content"],"additionalProperties":false}`))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func l4ObjectModel(meta bool) *testutil.MockLanguageModel {
	model := l3Model()
	in, out, total := int64(10), int64(20), int64(30)
	model.DoGenerateFunc = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		res := &types.GenerateResult{Text: `{ "content": "Hello, world!" }`, Content: []types.ContentPart{types.TextContent{Text: `{ "content": "Hello, world!" }`}},
			FinishReason: types.FinishReasonStop, Usage: types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total,
				InputDetails: &types.InputTokenDetails{NoCacheTokens: &in}, OutputDetails: &types.OutputTokenDetails{TextTokens: &out}},
			ResponseMetadata: &types.ResponseMetadata{ID: "id-1", ModelID: "m-1", Timestamp: time.UnixMilli(123)}}
		if meta {
			res.ProviderMetadata = map[string]interface{}{"testProvider": map[string]interface{}{"testKey": "testValue"}}
			res.ResponseMetadata = &types.ResponseMetadata{ID: "test-id-from-model", ModelID: "test-response-model-id", Timestamp: time.UnixMilli(10000)}
		}
		return res, nil
	}
	return model
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateObject > should record telemetry data when isEnabled is not explicitly set
func TestTSPortH4LegacyGenerateObjectDefaultEnabled(t *testing.T) {
	rec, tel := l4Run(t, nil)
	if _, err := ai.GenerateObject(context.Background(), ai.GenerateObjectOptions{Model: l4ObjectModel(false), Prompt: "prompt", Telemetry: tel, //nolint:staticcheck // TS generateObject parity
		Schema: l4ContentSchema(t)}); err != nil {
		t.Fatal(err)
	}
	l4Check(t, rec, l4Snapshot(t, "generateObject > should record telemetry data when isEnabled is not explicitly set"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with generateObject > should record telemetry data when enabled
func TestTSPortH4LegacyGenerateObjectEnabled(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled, o.FunctionID = telemetry.Bool(true), "test-function-id" })
	topK, topP, freq, pres, temp := 1, 0.2, 0.3, 0.4, 0.5
	if _, err := ai.GenerateObject(context.Background(), ai.GenerateObjectOptions{Model: l4ObjectModel(true), Prompt: "prompt", Telemetry: tel, //nolint:staticcheck // TS generateObject parity
		Schema: l4ContentSchema(t), SchemaName: "test-name", SchemaDescription: "test description",
		TopK: &topK, TopP: &topP, FrequencyPenalty: &freq, PresencePenalty: &pres, Temperature: &temp,
		Headers: map[string]string{"header1": "value1", "header2": "value2"}}); err != nil {
		t.Fatal(err)
	}
	// TS topK is a number (0.1 in the test); the Go option is an int, so 1.
	l4Check(t, rec, l4Snapshot(t, "generateObject > should record telemetry data when enabled"), map[int]map[string]interface{}{
		0: {"ai.settings.topK": float64(1)}, 1: {"ai.settings.topK": float64(1), "gen_ai.request.top_k": float64(1)}})
}

func l4ObjectStreamModel(meta bool) *testutil.MockLanguageModel {
	chunks := []provider.StreamChunk{l4StreamMeta()}
	for _, d := range []string{"{ ", `"content": `, `"Hello, `, "world", `!"`, " }"} {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: d})
	}
	if meta {
		chunks = append(chunks, l4StreamFinish(`{"testProvider":{"testKey":"testValue"}}`))
	} else {
		chunks = append(chunks, l4StreamFinish(""))
	}
	return l4StreamModel(chunks...)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamObject > should record telemetry data when isEnabled is not explicitly set
func TestTSPortH4LegacyStreamObjectDefaultEnabled(t *testing.T) {
	rec, tel := l4Run(t, nil)
	if _, err := ai.StreamObject(context.Background(), ai.StreamObjectOptions{Model: l4ObjectStreamModel(false), Prompt: "prompt", Telemetry: tel, //nolint:staticcheck // TS streamObject parity
		Schema: l4ContentSchema(t)}); err != nil {
		t.Fatal(err)
	}
	l4Check(t, rec, l4Snapshot(t, "streamObject > should record telemetry data when isEnabled is not explicitly set"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamObject > should record telemetry data when enabled
func TestTSPortH4LegacyStreamObjectEnabled(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled, o.FunctionID = telemetry.Bool(true), "test-function-id" })
	topK, topP, freq, pres, temp := 1, 0.2, 0.3, 0.4, 0.5
	if _, err := ai.StreamObject(context.Background(), ai.StreamObjectOptions{Model: l4ObjectStreamModel(true), Prompt: "prompt", Telemetry: tel, //nolint:staticcheck // TS streamObject parity
		Schema: l4ContentSchema(t), SchemaName: "test-name", SchemaDescription: "test description",
		TopK: &topK, TopP: &topP, FrequencyPenalty: &freq, PresencePenalty: &pres, Temperature: &temp,
		Headers: map[string]string{"header1": "value1", "header2": "value2"}}); err != nil {
		t.Fatal(err)
	}
	l4Check(t, rec, l4Snapshot(t, "streamObject > should record telemetry data when enabled"), map[int]map[string]interface{}{
		0: {"ai.settings.topK": float64(1)}, 1: {"ai.settings.topK": float64(1), "gen_ai.request.top_k": float64(1)}})
}

// l4Recorder is an integration that keeps the OnError events it is given.
type l4Recorder struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	errors []telemetry.TelemetryErrorEvent
}

func (r *l4Recorder) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errors = append(r.errors, e)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamObject > should pass correct callId to onError when doStream throws
func TestTSPortH4LegacyStreamObjectOnErrorCallID(t *testing.T) {
	rec := &l4Recorder{}
	model := l3Model()
	model.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return nil, errors.New("doStream failure")
	}
	_, _ = ai.StreamObject(context.Background(), ai.StreamObjectOptions{Model: model, Prompt: "prompt", Schema: l4ContentSchema(t), //nolint:staticcheck // TS streamObject parity
		Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{rec}}})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.errors) != 1 {
		t.Fatalf("onError calls = %d, want 1", len(rec.errors))
	}
	if rec.errors[0].CallID == "" {
		t.Errorf("onError callId is empty")
	}
	if rec.errors[0].Error == nil || rec.errors[0].Error.Error() != "doStream failure" {
		t.Errorf("onError error = %v, want doStream failure", rec.errors[0].Error)
	}
}
