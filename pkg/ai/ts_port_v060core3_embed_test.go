package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Ports of packages/ai/src/embed/embed.test.ts. The TS mock model is
// provider "mock-provider", model "mock-model-id"; TS embeds the user agent
// `ai/<VERSION>` (mocked to 0.0.0-test), Go `version.UserAgent()`.
//
// Go differences used throughout:
//   - Embed has no `_internal.generateCallId`: the call id is generated, so
//     the "correct event information" cases check it is set and shared.
//   - The Go events are shared with EmbedMany: Values / Value / Embeddings /
//     Responses are one-element slices where TS embed has value / embedding /
//     response.
//   - TS defaults runtimeContext to {}; Go leaves it nil when unset.

var (
	v060c3EmbedValue     = "sunny day at the beach"
	v060c3EmbedEmbedding = []float64{0.1, 0.2, 0.3}
)

func v060c3EmbedModel(fn func(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error)) *testutil.MockEmbeddingModel {
	return &testutil.MockEmbeddingModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoEmbedFunc: fn}
}

// v060c3MockEmbed mirrors the TS mockEmbed helper: it checks the value and
// returns the embedding with the given usage, response, metadata and warnings.
func v060c3MockEmbed(t *testing.T, usage types.EmbeddingUsage, response types.EmbeddingResponse, metadata map[string]interface{}, warnings []types.Warning) func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	return func(_ context.Context, input string, _ *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
		if input != v060c3EmbedValue {
			t.Errorf("doEmbed value = %q", input)
		}
		return &types.EmbeddingResult{Embedding: v060c3EmbedEmbedding, Usage: usage, Response: response, ProviderMetadata: metadata, Warnings: warnings}, nil
	}
}

func v060c3EmptyResponse() types.EmbeddingResponse {
	return types.EmbeddingResponse{Headers: map[string]string{}, Body: map[string]interface{}{}}
}

func v060c3Embed(t *testing.T, opts EmbedOptions) *EmbedResult {
	t.Helper()
	if opts.Input == "" {
		opts.Input = v060c3EmbedValue
	}
	res, err := Embed(context.Background(), opts)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	return res
}

// v060c3EmbedIntegration records the integration OnFinish and OnError calls.
type v060c3EmbedIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu      sync.Mutex
	finish  int
	errored int
}

func (r *v060c3EmbedIntegration) OnFinish(context.Context, telemetry.TelemetryFinishEvent) {
	r.mu.Lock()
	r.finish++
	r.mu.Unlock()
}

func (r *v060c3EmbedIntegration) OnError(context.Context, telemetry.TelemetryErrorEvent) {
	r.mu.Lock()
	r.errored++
	r.mu.Unlock()
}

func v060c3Warnings() []types.Warning {
	return []types.Warning{
		{Type: "other", Message: "Setting is not supported"},
		{Type: "unsupported", Feature: "dimensions", Details: "Dimensions parameter not supported"},
	}
}

func TestV060Core3EmbedResult(t *testing.T) {
	// TS: packages/ai/src/embed/embed.test.ts :: result.embedding > should generate embedding
	t.Run("embedding", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{}, v060c3EmptyResponse(), nil, nil))})
		if !reflect.DeepEqual(res.Embedding, v060c3EmbedEmbedding) {
			t.Fatalf("embedding = %v", res.Embedding)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: result.embedding > should reject when the model returns no embeddings
	t.Run("no embeddings", func(t *testing.T) {
		model := v060c3EmbedModel(func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
			return &types.EmbeddingResult{Usage: types.EmbeddingUsage{Tokens: 5}, Warnings: []types.Warning{}}, nil
		})
		integration := &v060c3EmbedIntegration{}
		_, err := Embed(context.Background(), EmbedOptions{Model: model, Input: v060c3EmbedValue,
			Telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integration}}})
		var invalid *providererrors.InvalidResponseDataError
		if !errors.As(err, &invalid) {
			t.Fatalf("error = %T %v, want InvalidResponseDataError", err, err)
		}
		if invalid.Message != "No embedding generated." || !reflect.DeepEqual(invalid.Data, [][]float64{}) {
			t.Fatalf("error = %#v", invalid)
		}
		if len(model.EmbedCalls) != 1 {
			t.Fatalf("doEmbed calls = %d, want 1", len(model.EmbedCalls))
		}
		if integration.finish != 0 || integration.errored != 1 {
			t.Fatalf("integration onEnd = %d, onError = %d; want 0, 1", integration.finish, integration.errored)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: result.response > should include response in the result
	t.Run("response", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{},
			types.EmbeddingResponse{Body: map[string]interface{}{"foo": "bar"}, Headers: map[string]string{"foo": "bar"}}, nil, nil))})
		if !reflect.DeepEqual(res.Response.Body, map[string]interface{}{"foo": "bar"}) || !reflect.DeepEqual(res.Response.Headers, map[string]string{"foo": "bar"}) {
			t.Fatalf("response = %#v", res.Response)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: result.value > should include value in the result
	t.Run("value", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{}, v060c3EmptyResponse(), nil, nil))})
		if res.Value != v060c3EmbedValue {
			t.Fatalf("value = %q", res.Value)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: result.usage > should include usage in the result
	t.Run("usage", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{Tokens: 10}, v060c3EmptyResponse(), nil, nil))})
		if !reflect.DeepEqual(res.Usage, types.EmbeddingUsage{Tokens: 10}) {
			t.Fatalf("usage = %#v", res.Usage)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: result.providerMetadata > should include provider metadata when returned by the model
	t.Run("provider metadata", func(t *testing.T) {
		metadata := map[string]interface{}{"gateway": map[string]interface{}{"routing": map[string]interface{}{"resolvedProvider": "test-provider"}}}
		res := v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{},
			types.EmbeddingResponse{Headers: map[string]string{}, Body: map[string]interface{}{}}, metadata, nil))})
		if !reflect.DeepEqual(res.ProviderMetadata, metadata) {
			t.Fatalf("providerMetadata = %#v", res.ProviderMetadata)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.headers > should set headers
	t.Run("headers", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{
			Model: v060c3EmbedModel(func(_ context.Context, _ string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
				want := map[string]string{"custom-request-header": "request-header-value", "user-agent": version.UserAgent()}
				if !reflect.DeepEqual(opts.Headers, want) {
					t.Errorf("headers = %v, want %v", opts.Headers, want)
				}
				return &types.EmbeddingResult{Embedding: v060c3EmbedEmbedding, Warnings: []types.Warning{}}, nil
			}),
			Headers: map[string]string{"custom-request-header": "request-header-value"},
		})
		if !reflect.DeepEqual(res.Embedding, v060c3EmbedEmbedding) {
			t.Fatalf("embedding = %v", res.Embedding)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.providerOptions > should pass provider options to model
	t.Run("provider options", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{
			Input: "test-input",
			Model: v060c3EmbedModel(func(_ context.Context, _ string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
				want := map[string]interface{}{"aProvider": map[string]interface{}{"someKey": "someValue"}}
				if !reflect.DeepEqual(opts.ProviderOptions, want) {
					t.Errorf("providerOptions = %v", opts.ProviderOptions)
				}
				return &types.EmbeddingResult{Embedding: []float64{1, 2, 3}, Warnings: []types.Warning{}}, nil
			}),
			ProviderOptions: map[string]interface{}{"aProvider": map[string]interface{}{"someKey": "someValue"}},
		})
		if !reflect.DeepEqual(res.Embedding, []float64{1, 2, 3}) {
			t.Fatalf("embedding = %v", res.Embedding)
		}
	})
}

func TestV060Core3EmbedWarnings(t *testing.T) {
	var logged []LogWarningsOptions
	SetLogWarnings(func(o LogWarningsOptions) { logged = append(logged, o) })
	t.Cleanup(func() { SetLogWarnings(nil) })

	// TS: packages/ai/src/embed/embed.test.ts :: result.warnings > should include warnings in the result
	t.Run("in result", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
			return &types.EmbeddingResult{Embedding: v060c3EmbedEmbedding, Warnings: v060c3Warnings()}, nil
		})})
		if !reflect.DeepEqual(res.Warnings, v060c3Warnings()) {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: result.warnings > should default missing v2 provider warnings to an empty array
	//
	// Go has no v2 model type: a model that returns no warnings (nil) is the
	// equivalent.
	t.Run("missing warnings", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
			return &types.EmbeddingResult{Embedding: v060c3EmbedEmbedding, Usage: types.EmbeddingUsage{Tokens: 1}}, nil
		})})
		if res.Warnings == nil || len(res.Warnings) != 0 {
			t.Fatalf("warnings = %#v, want []", res.Warnings)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: logWarnings > should call logWarnings with the correct warnings
	t.Run("logWarnings", func(t *testing.T) {
		logged = nil
		v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
			return &types.EmbeddingResult{Embedding: v060c3EmbedEmbedding, Warnings: v060c3Warnings()}, nil
		})})
		want := []LogWarningsOptions{{Warnings: v060c3Warnings(), Provider: "mock-provider", Model: "mock-model-id"}}
		if !reflect.DeepEqual(logged, want) {
			t.Fatalf("logWarnings calls = %#v", logged)
		}
	})
}

func TestV060Core3EmbedOnStart(t *testing.T) {
	plain := func(t *testing.T) *testutil.MockEmbeddingModel {
		return v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{}, v060c3EmptyResponse(), nil, nil))
	}

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart > should send correct event information
	t.Run("event information", func(t *testing.T) {
		var got EmbedOnStartEvent
		v060c3Embed(t, EmbedOptions{Model: plain(t), Telemetry: &TelemetrySettings{FunctionID: "test-function"},
			OnStart: func(e EmbedOnStartEvent) { got = e }})
		if got.CallID == "" || got.OperationID != "ai.embed" || got.Provider != "mock-provider" || got.ModelID != "mock-model-id" ||
			got.Dimensions != nil || got.MaxRetries != 2 || got.ProviderOptions != nil || got.RuntimeContext != nil ||
			!reflect.DeepEqual(got.Values, []string{v060c3EmbedValue}) ||
			!reflect.DeepEqual(got.Headers, map[string]string{"user-agent": version.UserAgent()}) {
			t.Fatalf("start event = %#v", got)
		}
	})

	// The event type carries no telemetry settings fields.
	noTelemetryFields := func(t *testing.T) {
		typ := reflect.TypeOf(EmbedOnStartEvent{})
		for _, name := range []string{"IsEnabled", "RecordInputs", "RecordOutputs", "FunctionID"} {
			if _, ok := typ.FieldByName(name); ok {
				t.Fatalf("start event has field %s", name)
			}
		}
	}
	settings := func(functionID string) *TelemetrySettings {
		enabled, inputs, outputs := true, false, true
		return &TelemetrySettings{IsEnabled: &enabled, RecordInputs: &inputs, RecordOutputs: &outputs, FunctionID: functionID}
	}

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart > should include telemetry fields
	t.Run("telemetry fields", func(t *testing.T) {
		called := false
		v060c3Embed(t, EmbedOptions{Model: plain(t), Telemetry: settings("embed-fn"), OnStart: func(EmbedOnStartEvent) { called = true }})
		if !called {
			t.Fatal("onStart not called")
		}
		noTelemetryFields(t)
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart > should accept deprecated experimental_telemetry as an alias for telemetry
	t.Run("experimental telemetry alias", func(t *testing.T) {
		called := false
		v060c3Embed(t, EmbedOptions{Model: plain(t), ExperimentalTelemetry: settings("embed-fn-deprecated"), OnStart: func(EmbedOnStartEvent) { called = true }})
		if !called {
			t.Fatal("onStart not called")
		}
		noTelemetryFields(t)
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart > should include model information
	t.Run("model information", func(t *testing.T) {
		var got EmbedOnStartEvent
		v060c3Embed(t, EmbedOptions{Model: plain(t), OnStart: func(e EmbedOnStartEvent) { got = e }})
		if got.Provider != "mock-provider" || got.ModelID != "mock-model-id" || got.OperationID != "ai.embed" {
			t.Fatalf("start event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart > should be called before doEmbed
	t.Run("before doEmbed", func(t *testing.T) {
		var order []string
		v060c3Embed(t, EmbedOptions{
			Model: v060c3EmbedModel(func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
				order = append(order, "doEmbed")
				return &types.EmbeddingResult{Embedding: v060c3EmbedEmbedding, Warnings: []types.Warning{}}, nil
			}),
			OnStart: func(EmbedOnStartEvent) { order = append(order, "onStart") },
		})
		if !reflect.DeepEqual(order, []string{"onStart", "doEmbed"}) {
			t.Fatalf("order = %v", order)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart > should not break embedding when callback throws
	t.Run("callback throws", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{Model: plain(t), OnStart: func(EmbedOnStartEvent) { panic(errors.New("callback error")) }})
		if !reflect.DeepEqual(res.Embedding, v060c3EmbedEmbedding) {
			t.Fatalf("embedding = %v", res.Embedding)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart > should include providerOptions and headers
	t.Run("provider options and headers", func(t *testing.T) {
		var got EmbedOnStartEvent
		v060c3Embed(t, EmbedOptions{Model: plain(t), Headers: map[string]string{"x-custom": "header-value"},
			ProviderOptions: map[string]interface{}{"myProvider": map[string]interface{}{"key": "value"}},
			OnStart:         func(e EmbedOnStartEvent) { got = e }})
		if !reflect.DeepEqual(got.Headers, map[string]string{"x-custom": "header-value", "user-agent": version.UserAgent()}) {
			t.Fatalf("headers = %v", got.Headers)
		}
		if !reflect.DeepEqual(got.ProviderOptions, map[string]interface{}{"myProvider": map[string]interface{}{"key": "value"}}) {
			t.Fatalf("providerOptions = %v", got.ProviderOptions)
		}
	})
}

func TestV060Core3EmbedOnEnd(t *testing.T) {
	SetLogWarnings(func(LogWarningsOptions) {})
	t.Cleanup(func() { SetLogWarnings(nil) })
	plain := func(t *testing.T) *testutil.MockEmbeddingModel {
		return v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{}, v060c3EmptyResponse(), nil, nil))
	}

	// TS: packages/ai/src/embed/embed.test.ts :: options.onEnd > should send correct event information
	t.Run("event information", func(t *testing.T) {
		var got EmbedOnFinishEvent
		v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{Tokens: 10}, v060c3EmptyResponse(), nil, nil)),
			Telemetry: &TelemetrySettings{FunctionID: "test-function"}, OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if got.CallID == "" || got.OperationID != "ai.embed" || got.Provider != "mock-provider" || got.ModelID != "mock-model-id" ||
			got.ProviderMetadata != nil || got.RuntimeContext != nil ||
			!reflect.DeepEqual(got.Value, []string{v060c3EmbedValue}) ||
			!reflect.DeepEqual(got.Embeddings, [][]float64{v060c3EmbedEmbedding}) ||
			!reflect.DeepEqual(got.Usage, types.EmbeddingUsage{Tokens: 10}) ||
			!reflect.DeepEqual(got.Warnings, []types.Warning{}) ||
			!reflect.DeepEqual(got.Responses, []types.EmbeddingResponse{v060c3EmptyResponse()}) {
			t.Fatalf("end event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onEnd > should include embedding and usage in event
	t.Run("embedding and usage", func(t *testing.T) {
		var got EmbedOnFinishEvent
		v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{Tokens: 15}, v060c3EmptyResponse(), nil, nil)),
			OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if !reflect.DeepEqual(got.Embeddings, [][]float64{v060c3EmbedEmbedding}) || !reflect.DeepEqual(got.Usage, types.EmbeddingUsage{Tokens: 15}) ||
			!reflect.DeepEqual(got.Value, []string{v060c3EmbedValue}) {
			t.Fatalf("end event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onEnd > should include model information
	t.Run("model information", func(t *testing.T) {
		var got EmbedOnFinishEvent
		v060c3Embed(t, EmbedOptions{Model: plain(t), OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if got.Provider != "mock-provider" || got.ModelID != "mock-model-id" || got.OperationID != "ai.embed" {
			t.Fatalf("end event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onEnd > should include warnings and providerMetadata
	t.Run("warnings and provider metadata", func(t *testing.T) {
		var got EmbedOnFinishEvent
		warnings := []types.Warning{{Type: "other", Message: "test warning"}}
		metadata := map[string]interface{}{"gateway": map[string]interface{}{"routing": map[string]interface{}{"resolvedProvider": "test"}}}
		v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{}, v060c3EmptyResponse(), metadata, warnings)),
			OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if !strings.Contains(string(got.ProviderMetadata), `"resolvedProvider":"test"`) || !v060c3SameJSON(t, string(got.ProviderMetadata), `{"gateway":{"routing":{"resolvedProvider":"test"}}}`) {
			t.Fatalf("providerMetadata = %s", got.ProviderMetadata)
		}
		if !reflect.DeepEqual(got.Warnings, warnings) {
			t.Fatalf("warnings = %#v", got.Warnings)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onEnd > should include response data
	t.Run("response data", func(t *testing.T) {
		var got EmbedOnFinishEvent
		response := types.EmbeddingResponse{Headers: map[string]string{"x-resp": "val"}, Body: map[string]interface{}{"result": "ok"}}
		v060c3Embed(t, EmbedOptions{Model: v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{}, response, nil, nil)),
			OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if !reflect.DeepEqual(got.Responses, []types.EmbeddingResponse{response}) {
			t.Fatalf("responses = %#v", got.Responses)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onEnd > should be called after doEmbed
	t.Run("after doEmbed", func(t *testing.T) {
		var order []string
		v060c3Embed(t, EmbedOptions{
			Model: v060c3EmbedModel(func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
				order = append(order, "doEmbed")
				return &types.EmbeddingResult{Embedding: v060c3EmbedEmbedding, Warnings: []types.Warning{}}, nil
			}),
			OnEnd: func(EmbedOnFinishEvent) { order = append(order, "onEnd") },
		})
		if !reflect.DeepEqual(order, []string{"doEmbed", "onEnd"}) {
			t.Fatalf("order = %v", order)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onEnd > should not break embedding when callback throws
	t.Run("callback throws", func(t *testing.T) {
		res := v060c3Embed(t, EmbedOptions{Model: plain(t), OnEnd: func(EmbedOnFinishEvent) { panic(errors.New("callback error")) }})
		if !reflect.DeepEqual(res.Embedding, v060c3EmbedEmbedding) {
			t.Fatalf("embedding = %v", res.Embedding)
		}
	})
}

func TestV060Core3EmbedOnStartAndOnEnd(t *testing.T) {
	plain := func(t *testing.T) *testutil.MockEmbeddingModel {
		return v060c3EmbedModel(v060c3MockEmbed(t, types.EmbeddingUsage{}, v060c3EmptyResponse(), nil, nil))
	}

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart and onEnd together > should have consistent callId across both events
	t.Run("consistent callId", func(t *testing.T) {
		var start EmbedOnStartEvent
		var end EmbedOnFinishEvent
		v060c3Embed(t, EmbedOptions{Model: plain(t), OnStart: func(e EmbedOnStartEvent) { start = e }, OnEnd: func(e EmbedOnFinishEvent) { end = e }})
		if start.CallID == "" || start.CallID != end.CallID {
			t.Fatalf("callIds = %q, %q", start.CallID, end.CallID)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart and onEnd together > should call onStart before doEmbed and onEnd after
	t.Run("order", func(t *testing.T) {
		var order []string
		v060c3Embed(t, EmbedOptions{
			Model: v060c3EmbedModel(func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
				order = append(order, "doEmbed")
				return &types.EmbeddingResult{Embedding: v060c3EmbedEmbedding, Warnings: []types.Warning{}}, nil
			}),
			OnStart: func(EmbedOnStartEvent) { order = append(order, "onStart") },
			OnEnd:   func(EmbedOnFinishEvent) { order = append(order, "onEnd") },
		})
		if !reflect.DeepEqual(order, []string{"onStart", "doEmbed", "onEnd"}) {
			t.Fatalf("order = %v", order)
		}
	})

	// TS: packages/ai/src/embed/embed.test.ts :: options.onStart and onEnd together > should still call onEnd when onStart throws
	t.Run("onStart throws", func(t *testing.T) {
		endCalled := false
		res := v060c3Embed(t, EmbedOptions{Model: plain(t), OnStart: func(EmbedOnStartEvent) { panic(errors.New("start error")) },
			OnEnd: func(EmbedOnFinishEvent) { endCalled = true }})
		if !reflect.DeepEqual(res.Embedding, v060c3EmbedEmbedding) || !endCalled {
			t.Fatalf("embedding = %v, onEnd called = %v", res.Embedding, endCalled)
		}
	})
}
