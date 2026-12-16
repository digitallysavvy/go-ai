package ai

import (
	"context"
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// v060c3DimModel is the TS MockEmbeddingModelV4 of embed-dimensions.test.ts:
// every call returns [0.1, 0.2, 0.3] per value and records its values,
// dimensions and provider options. failFirst makes the first call fail with
// a retryable 429 (retry-after-ms 0).
type v060c3DimModel struct {
	maxPerCall int
	maxBytes   int
	parallel   bool
	failFirst  bool

	mu    sync.Mutex
	calls []v060c3DimCall
	tries int
}

type v060c3DimCall struct {
	values          []string
	dimensions      *int
	providerOptions map[string]interface{}
}

func (m *v060c3DimModel) SpecificationVersion() string { return "v3" }
func (m *v060c3DimModel) Provider() string             { return "mock-provider" }
func (m *v060c3DimModel) ModelID() string              { return "mock-model-id" }
func (m *v060c3DimModel) MaxEmbeddingsPerCall() int    { return m.maxPerCall }
func (m *v060c3DimModel) SupportsParallelCalls() bool  { return m.parallel }
func (m *v060c3DimModel) MaxInputBytesPerCall() int    { return m.maxBytes }

func (m *v060c3DimModel) record(values []string, opts *provider.EmbedModelOptions) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tries++
	if m.failFirst && m.tries == 1 {
		return &providererrors.ProviderError{StatusCode: 429, Message: "Retry this request", ResponseHeaders: map[string]string{"retry-after-ms": "0"}}
	}
	call := v060c3DimCall{values: append([]string(nil), values...)}
	if opts != nil {
		call.dimensions, call.providerOptions = opts.Dimensions, opts.ProviderOptions
	}
	m.calls = append(m.calls, call)
	return nil
}

func (m *v060c3DimModel) DoEmbed(_ context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	if err := m.record([]string{input}, opts); err != nil {
		return nil, err
	}
	return &types.EmbeddingResult{Embedding: []float64{0.1, 0.2, 0.3}, Warnings: []types.Warning{}}, nil
}

func (m *v060c3DimModel) DoEmbedMany(_ context.Context, inputs []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	if err := m.record(inputs, opts); err != nil {
		return nil, err
	}
	out := make([][]float64, len(inputs))
	for i := range out {
		out[i] = []float64{0.1, 0.2, 0.3}
	}
	return &types.EmbeddingsResult{Embeddings: out, Warnings: []types.Warning{}}, nil
}

// v060c3DimIntegration records the integration start and embed-start events.
type v060c3DimIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu          sync.Mutex
	starts      []telemetry.TelemetryStartEvent
	embedStarts []telemetry.EmbeddingModelCallStartEvent
}

func (r *v060c3DimIntegration) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	r.mu.Lock()
	r.starts = append(r.starts, e)
	r.mu.Unlock()
	return ctx
}

func (r *v060c3DimIntegration) OnEmbedStart(_ context.Context, e telemetry.EmbeddingModelCallStartEvent) {
	r.mu.Lock()
	r.embedStarts = append(r.embedStarts, e)
	r.mu.Unlock()
}

type v060c3DimRunOptions struct {
	dimensions      *int
	providerOptions map[string]interface{}
	onStart         func(dimensions *int)
	telemetry       *TelemetrySettings
	maxRetries      *int
}

type v060c3DimCase struct {
	name     string
	model    func() *v060c3DimModel
	run      func(m *v060c3DimModel, o v060c3DimRunOptions) error
	expected [][]string
}

func v060c3DimCases() []v060c3DimCase {
	embedMany := func(m *v060c3DimModel, o v060c3DimRunOptions) error {
		_, err := EmbedMany(context.Background(), EmbedManyOptions{Model: m, Inputs: []string{"one", "two", "three"},
			Dimensions: o.dimensions, ProviderOptions: o.providerOptions, Telemetry: o.telemetry, MaxRetries: o.maxRetries,
			OnStart: func(e EmbedOnStartEvent) {
				if o.onStart != nil {
					o.onStart(e.Dimensions)
				}
			}})
		return err
	}
	return []v060c3DimCase{
		{"embed", func() *v060c3DimModel { return &v060c3DimModel{maxPerCall: 100} },
			func(m *v060c3DimModel, o v060c3DimRunOptions) error {
				_, err := Embed(context.Background(), EmbedOptions{Model: m, Input: "one",
					Dimensions: o.dimensions, ProviderOptions: o.providerOptions, Telemetry: o.telemetry, MaxRetries: o.maxRetries,
					OnStart: func(e EmbedOnStartEvent) {
						if o.onStart != nil {
							o.onStart(e.Dimensions)
						}
					}})
				return err
			}, [][]string{{"one"}}},
		{"embedMany without chunking", func() *v060c3DimModel { return &v060c3DimModel{maxPerCall: math.MaxInt32} }, embedMany, [][]string{{"one", "two", "three"}}},
		{"embedMany with sequential chunks", func() *v060c3DimModel { return &v060c3DimModel{maxPerCall: 2} }, embedMany, [][]string{{"one", "two"}, {"three"}}},
		{"embedMany with parallel chunks", func() *v060c3DimModel { return &v060c3DimModel{maxPerCall: 2, parallel: true} }, embedMany, [][]string{{"one", "two"}, {"three"}}},
		{"embedMany with input byte chunks", func() *v060c3DimModel { return &v060c3DimModel{maxPerCall: math.MaxInt32, maxBytes: 6} }, embedMany, [][]string{{"one", "two"}, {"three"}}},
	}
}

func v060c3CallValues(m *v060c3DimModel) [][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := [][]string{}
	for _, c := range m.calls {
		out = append(out, c.values)
	}
	return out
}

// v060c3SameBatches compares the batches as a set when parallel calls may
// finish in any order.
func v060c3SameBatches(got, want [][]string) bool {
	if len(got) != len(want) {
		return false
	}
	used := make([]bool, len(want))
	for _, g := range got {
		found := false
		for i, w := range want {
			if !used[i] && reflect.DeepEqual(g, w) {
				used[i], found = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestV060Core3EmbedDimensions(t *testing.T) {
	three := 3
	for _, c := range v060c3DimCases() {
		c := c
		// TS: packages/ai/src/embed/embed-dimensions.test.ts :: $name dimensions > forwards dimensions and leaves provider options unchanged
		t.Run(c.name+"/forwards dimensions", func(t *testing.T) {
			m := c.model()
			providerOptions := map[string]interface{}{"test": map[string]interface{}{"dimensions": 2}}
			integration := &v060c3DimIntegration{}
			var starts []*int
			err := c.run(m, v060c3DimRunOptions{dimensions: &three, providerOptions: providerOptions,
				onStart:   func(d *int) { starts = append(starts, d) },
				telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integration}}})
			if err != nil {
				t.Fatal(err)
			}
			if !v060c3SameBatches(v060c3CallValues(m), c.expected) {
				t.Fatalf("doEmbed values = %v, want %v", v060c3CallValues(m), c.expected)
			}
			for _, call := range m.calls {
				if call.dimensions == nil || *call.dimensions != 3 {
					t.Fatalf("call dimensions = %v", call.dimensions)
				}
				if !reflect.DeepEqual(call.providerOptions, map[string]interface{}{"test": map[string]interface{}{"dimensions": 2}}) {
					t.Fatalf("call providerOptions = %v", call.providerOptions)
				}
			}
			if len(starts) != 1 || starts[0] == nil || *starts[0] != 3 {
				t.Fatalf("onStart dimensions = %v", starts)
			}
			if len(integration.starts) != 1 || integration.starts[0].Dimensions == nil || *integration.starts[0].Dimensions != 3 {
				t.Fatalf("integration onStart = %#v", integration.starts)
			}
			if len(integration.embedStarts) != len(c.expected) {
				t.Fatalf("onEmbedStart calls = %d, want %d", len(integration.embedStarts), len(c.expected))
			}
			for _, e := range integration.embedStarts {
				if e.Dimensions == nil || *e.Dimensions != 3 {
					t.Fatalf("onEmbedStart dimensions = %v", e.Dimensions)
				}
			}
		})

		// TS: packages/ai/src/embed/embed-dimensions.test.ts :: $name dimensions > leaves dimensions unspecified when omitted
		t.Run(c.name+"/omitted", func(t *testing.T) {
			m := c.model()
			if err := c.run(m, v060c3DimRunOptions{}); err != nil {
				t.Fatal(err)
			}
			if !v060c3SameBatches(v060c3CallValues(m), c.expected) {
				t.Fatalf("doEmbed values = %v", v060c3CallValues(m))
			}
			for _, call := range m.calls {
				if call.dimensions != nil {
					t.Fatalf("call dimensions = %d, want unset", *call.dimensions)
				}
			}
		})

		// TS: packages/ai/src/embed/embed-dimensions.test.ts :: $name dimensions > rejects invalid dimensions %s before calling the model
		//
		// Go Dimensions is *int: of the TS values 0, -1, 1.5, NaN, Infinity
		// and -Infinity only the integers can be passed.
		t.Run(c.name+"/invalid", func(t *testing.T) {
			for _, d := range []int{0, -1} {
				d := d
				m := c.model()
				err := c.run(m, v060c3DimRunOptions{dimensions: &d})
				var invalid *providererrors.InvalidArgumentError
				if !errors.As(err, &invalid) || invalid.Field != "dimensions" || invalid.Value != d {
					t.Fatalf("dimensions %d: error = %#v", d, err)
				}
				if m.tries != 0 {
					t.Fatalf("dimensions %d: model called %d times", d, m.tries)
				}
			}
		})

		// TS: packages/ai/src/embed/embed-dimensions.test.ts :: $name dimensions > preserves dimensions when retrying a model call
		t.Run(c.name+"/retry", func(t *testing.T) {
			m := c.model()
			m.failFirst = true
			one := 1
			if err := c.run(m, v060c3DimRunOptions{dimensions: &three, maxRetries: &one}); err != nil {
				t.Fatal(err)
			}
			if m.tries != len(c.expected)+1 {
				t.Fatalf("attempts = %d, want %d", m.tries, len(c.expected)+1)
			}
			for _, call := range m.calls {
				if call.dimensions == nil || *call.dimensions != 3 {
					t.Fatalf("retried call dimensions = %v", call.dimensions)
				}
			}
		})
	}
}
