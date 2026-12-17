package telemetry_test

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const l4EmbedValue = "sunny day at the beach"

var l4EmbedManyValues = []string{"sunny day at the beach", "rainy afternoon in the city", "snowy night in the mountains"}

var l4EmbedManyVectors = [][]float64{{0.1, 0.2, 0.3}, {0.4, 0.5, 0.6}, {0.7, 0.8, 0.9}}

func l4EmbedModel(usage float64) *testutil.MockEmbeddingModel {
	return &testutil.MockEmbeddingModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoEmbedFunc: func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
			return &types.EmbeddingResult{Embedding: []float64{0.1, 0.2, 0.3}, Usage: types.EmbeddingUsage{Tokens: usage}}, nil
		}}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with embed > should omit usage attributes when the provider does not return usage
func TestTSPortH4LegacyEmbedWithoutUsage(t *testing.T) {
	rec, tel := l4Run(t, nil)
	res, err := ai.Embed(context.Background(), ai.EmbedOptions{Model: l4EmbedModel(math.NaN()), Input: l4EmbedValue, Telemetry: tel})
	if err != nil {
		t.Fatal(err)
	}
	if !math.IsNaN(res.Usage.Tokens) {
		t.Errorf("result.usage.tokens = %v, want NaN", res.Usage.Tokens)
	}
	for _, s := range rec.Started() {
		for _, kv := range s.Attributes() {
			if kv.Key == "ai.usage.tokens" {
				t.Errorf("%s has ai.usage.tokens", s.Name())
			}
		}
	}
	l4Check(t, rec, l4Snapshot(t, "embed > should omit usage attributes when the provider does not return usage"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with embed > should record telemetry data when enabled
func TestTSPortH4LegacyEmbedEnabled(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled, o.FunctionID = telemetry.Bool(true), "test-function-id" })
	if _, err := ai.Embed(context.Background(), ai.EmbedOptions{Model: l4EmbedModel(10), Input: l4EmbedValue, Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	l4Check(t, rec, l4Snapshot(t, "embed > should record telemetry data when enabled"), nil)
}

// l4EmbedManyModel returns the vectors of each batch it is called with and
// records the batches; tokens are those of the call, in order.
func l4EmbedManyModel(max int, tokens []float64, batches *[][]string) *testutil.MockEmbeddingModel {
	var mu sync.Mutex
	calls := 0
	return &testutil.MockEmbeddingModel{ProviderName: "mock-provider", ModelName: "mock-model-id", MaxEmbeddings: max,
		DoEmbedManyFunc: func(_ context.Context, in []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			mu.Lock()
			defer mu.Unlock()
			if batches != nil {
				*batches = append(*batches, append([]string(nil), in...))
			}
			if calls >= len(tokens) {
				return nil, errors.New("Unexpected call")
			}
			start := 0
			for i := 0; i < calls; i++ {
				start += len((*batches)[i])
			}
			res := &types.EmbeddingsResult{Embeddings: l4EmbedManyVectors[start : start+len(in)], Usage: types.EmbeddingUsage{Tokens: tokens[calls]}}
			calls++
			return res, nil
		}}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with embedMany > should record telemetry data when isEnabled is not explicitly set
func TestTSPortH4LegacyEmbedManyDefaultEnabled(t *testing.T) {
	rec, tel := l4Run(t, nil)
	var batches [][]string
	if _, err := ai.EmbedMany(context.Background(), ai.EmbedManyOptions{Model: l4EmbedManyModel(5, []float64{math.NaN()}, &batches), Inputs: l4EmbedManyValues, Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	l4Check(t, rec, l4Snapshot(t, "embedMany > should record telemetry data when isEnabled is not explicitly set"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with embedMany > should record telemetry data when enabled (multiple calls path)
func TestTSPortH4LegacyEmbedManyMultipleCalls(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled, o.FunctionID = telemetry.Bool(true), "test-function-id" })
	var batches [][]string
	if _, err := ai.EmbedMany(context.Background(), ai.EmbedManyOptions{Model: l4EmbedManyModel(2, []float64{10, 20}, &batches), Inputs: l4EmbedManyValues, Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	if len(batches) != 2 || len(batches[0]) != 2 || len(batches[1]) != 1 || batches[1][0] != l4EmbedManyValues[2] {
		t.Fatalf("batches = %v, want the first two values then the third", batches)
	}
	l4Check(t, rec, l4Snapshot(t, "embedMany > should record telemetry data when enabled (multiple calls path)"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with embedMany > should record telemetry data when enabled (single call path)
func TestTSPortH4LegacyEmbedManySingleCall(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled, o.FunctionID = telemetry.Bool(true), "test-function-id" })
	var batches [][]string
	if _, err := ai.EmbedMany(context.Background(), ai.EmbedManyOptions{Model: l4EmbedManyModel(0, []float64{10}, &batches), Inputs: l4EmbedManyValues, Telemetry: tel}); err != nil {
		t.Fatal(err)
	}
	l4Check(t, rec, l4Snapshot(t, "embedMany > should record telemetry data when enabled (single call path)"), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with embedMany > should correctly track telemetry spans for parallel doEmbed calls
func TestTSPortH4LegacyEmbedManyParallelCalls(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	release := make(chan struct{})
	reached := make(chan struct{}, 3)
	model := &testutil.MockEmbeddingModel{ProviderName: "mock-provider", ModelName: "mock-model-id", MaxEmbeddings: 1, ParallelSupport: true,
		DoEmbedManyFunc: func(ctx context.Context, in []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			index := 0
			for i, v := range l4EmbedManyValues {
				if v == in[0] {
					index = i
				}
			}
			reached <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Second):
				return nil, errors.New("watchdog: parallel doEmbed calls were not all reached")
			}
			return &types.EmbeddingsResult{Embeddings: [][]float64{l4EmbedManyVectors[index]}, Usage: types.EmbeddingUsage{Tokens: float64((index + 1) * 10)}}, nil
		}}
	done := make(chan error, 1)
	go func() {
		_, err := ai.EmbedMany(context.Background(), ai.EmbedManyOptions{Model: model, Inputs: l4EmbedManyValues, Telemetry: tel, MaxParallelCalls: 3})
		done <- err
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-reached:
		case <-time.After(20 * time.Second):
			t.Fatal("watchdog: not all three doEmbed calls ran in parallel")
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// TS reads the spans in call order; Go starts the parallel calls in any
	// order, so each span is matched to its own value instead.
	got := map[string]int64{}
	for _, s := range rec.Started() {
		if s.Name() != "ai.embedMany.doEmbed" {
			continue
		}
		var value string
		var tokens int64 = -1
		for _, kv := range s.Attributes() {
			switch kv.Key {
			case "ai.values":
				value = kv.Value.AsStringSlice()[0]
			case "ai.usage.tokens":
				tokens = kv.Value.AsInt64()
			}
		}
		got[value] = tokens
	}
	want := map[string]int64{`"sunny day at the beach"`: 10, `"rainy afternoon in the city"`: 20, `"snowy night in the mountains"`: 30}
	if len(got) != 3 || got[`"sunny day at the beach"`] != 10 || got[`"rainy afternoon in the city"`] != 20 || got[`"snowy night in the mountains"`] != 30 {
		t.Errorf("tokens by value = %v, want %v", got, want)
	}
}
