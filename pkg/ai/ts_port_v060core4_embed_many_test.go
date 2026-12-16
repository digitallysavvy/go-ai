package ai

import (
	"context"
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Ports of packages/ai/src/embed/embed-many.test.ts (the rows the map still
// listed as missing). The TS mock model is provider "mock-provider", model
// "mock-model-id". Go differences used throughout:
//   - EmbedMany has no `_internal.generateCallId`: the call id is generated, so
//     the "correct event information" cases check it is set and shared.
//   - TS `maxEmbeddingsPerCall: null` / `Infinity` is MaxEmbeddingsPerCall 0.
//   - TS `maxParallelCalls: Infinity` is MaxParallelCalls 0.
//   - TS defaults runtimeContext to {}; Go leaves it nil when unset.
//   - TS user agent `ai/0.0.0-test` is `version.UserAgent()`.

type v060c4ManyCall struct {
	values []string
	opts   provider.EmbedModelOptions
}

type v060c4ManyModel struct {
	max      int
	parallel bool
	maxBytes int
	fn       func(ctx context.Context, values []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error)
	// transform is the experimental provider-options transformer; nil means the
	// model does not implement it (see v060c4TransformModel).
	mu    sync.Mutex
	calls []v060c4ManyCall
}

func (m *v060c4ManyModel) SpecificationVersion() string { return "v4" }
func (m *v060c4ManyModel) Provider() string             { return "mock-provider" }
func (m *v060c4ManyModel) ModelID() string              { return "mock-model-id" }
func (m *v060c4ManyModel) MaxEmbeddingsPerCall() int    { return m.max }
func (m *v060c4ManyModel) SupportsParallelCalls() bool  { return m.parallel }

func (m *v060c4ManyModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	res, err := m.DoEmbedMany(ctx, []string{input}, opts)
	if err != nil {
		return nil, err
	}
	return &types.EmbeddingResult{Embedding: res.Embeddings[0], Usage: res.Usage, Warnings: res.Warnings}, nil
}

func (m *v060c4ManyModel) DoEmbedMany(ctx context.Context, values []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	call := v060c4ManyCall{values: append([]string(nil), values...)}
	if opts != nil {
		call.opts = *opts
	}
	m.mu.Lock()
	m.calls = append(m.calls, call)
	m.mu.Unlock()
	return m.fn(ctx, values, opts)
}

func (m *v060c4ManyModel) recorded() []v060c4ManyCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]v060c4ManyCall(nil), m.calls...)
}

// v060c4MaxBytesModel adds the input byte budget capability.
type v060c4MaxBytesModel struct{ *v060c4ManyModel }

func (m v060c4MaxBytesModel) MaxInputBytesPerCall() int { return m.maxBytes }

// v060c4TransformModel adds the experimental provider options transformer
// (EXPERIMENTAL_EMBEDDING_MODEL_PROVIDER_OPTIONS_TRANSFORMER).
type v060c4TransformModel struct {
	*v060c4ManyModel
	transform func(provider.EmbeddingProviderOptionsTransformInput) map[string]interface{}
}

func (m v060c4TransformModel) MaxInputBytesPerCall() int { return m.maxBytes }

func (m v060c4TransformModel) TransformEmbeddingProviderOptions(_ context.Context, in provider.EmbeddingProviderOptionsTransformInput) (map[string]interface{}, error) {
	return m.transform(in), nil
}

var (
	v060c4Values     = []string{"sunny day at the beach", "rainy afternoon in the city", "snowy night in the mountains"}
	v060c4Embeddings = [][]float64{{0.1, 0.2, 0.3}, {0.4, 0.5, 0.6}, {0.7, 0.8, 0.9}}
)

// v060c4Mock is the TS mockEmbed helper: it checks the values and returns the
// embeddings with the given usage, response, metadata and warnings.
func v060c4Mock(t *testing.T, usage types.EmbeddingUsage, response types.EmbeddingResponse, metadata map[string]interface{}, warnings []types.Warning) func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	return func(_ context.Context, values []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
		if !reflect.DeepEqual(values, v060c4Values) {
			t.Errorf("doEmbed values = %q", values)
		}
		return &types.EmbeddingsResult{Embeddings: v060c4Embeddings, Usage: usage, Responses: []types.EmbeddingResponse{response}, ProviderMetadata: metadata, Warnings: warnings}, nil
	}
}

func v060c4Empty() types.EmbeddingResponse {
	return types.EmbeddingResponse{Headers: map[string]string{}, Body: map[string]interface{}{}}
}

// v060c4Run runs EmbedMany with a watchdog.
func v060c4Run(t *testing.T, opts EmbedManyOptions) (*EmbedManyResult, error) {
	t.Helper()
	type out struct {
		res *EmbedManyResult
		err error
	}
	done := make(chan out, 1)
	go func() {
		res, err := EmbedMany(context.Background(), opts)
		done <- out{res, err}
	}()
	select {
	case o := <-done:
		return o.res, o.err
	case <-time.After(30 * time.Second):
		t.Fatal("EmbedMany did not return")
		return nil, nil
	}
}

func v060c4Must(t *testing.T, opts EmbedManyOptions) *EmbedManyResult {
	t.Helper()
	res, err := v060c4Run(t, opts)
	if err != nil {
		t.Fatalf("EmbedMany: %v", err)
	}
	return res
}

// v060c4Pass is a model body that returns len(values) as the embedding.
func v060c4Plain(t *testing.T) *v060c4ManyModel {
	return &v060c4ManyModel{max: 5, fn: v060c4Mock(t, types.EmbeddingUsage{}, v060c4Empty(), nil, nil)}
}

func TestV060Core4EmbedManyErrorHandling(t *testing.T) {
	for _, tc := range []struct {
		name    string
		max     int
		fn      func(values []string) [][]float64
		wantMsg string
		wantDat [][]float64
	}{
		// TS: packages/ai/src/embed/embed-many.test.ts :: error handling > should reject an embedding count mismatch in a single call
		{"single call", 0, func([]string) [][]float64 { return v060c4Embeddings[:2] }, "Expected 3 embeddings, but received 2.", v060c4Embeddings[:2]},
		// TS: packages/ai/src/embed/embed-many.test.ts :: error handling > should reject an embedding count mismatch in each chunk
		{"each chunk", 2, func(values []string) [][]float64 {
			out := make([][]float64, len(values))
			for i := range out {
				out[i] = v060c4Embeddings[0]
			}
			return out[:len(out)-1]
		}, "Expected 2 embeddings, but received 1.", [][]float64{v060c4Embeddings[0]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &v060c4ManyModel{max: tc.max, fn: func(_ context.Context, values []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
				return &types.EmbeddingsResult{Embeddings: tc.fn(values), Warnings: []types.Warning{}}, nil
			}}
			_, err := v060c4Run(t, EmbedManyOptions{Model: model, Inputs: v060c4Values})
			var invalid *providererrors.InvalidResponseDataError
			if !errors.As(err, &invalid) {
				t.Fatalf("error = %T %v, want InvalidResponseDataError", err, err)
			}
			if invalid.Message != tc.wantMsg || !reflect.DeepEqual(invalid.Data, tc.wantDat) {
				t.Fatalf("message = %q data = %#v", invalid.Message, invalid.Data)
			}
		})
	}
}

// v060c4Gated is a model whose calls start, wait for the test to release
// them, and end, recording `start-N` / `end-N` in order. Calls are numbered by
// arrival, as the TS callCount.
type v060c4Gated struct {
	mu      sync.Mutex
	count   int
	events  []string
	started chan int
	release []chan struct{}
	ended   chan int
}

func newV060c4Gated() *v060c4Gated {
	g := &v060c4Gated{started: make(chan int, 3), ended: make(chan int, 3)}
	for range 3 {
		g.release = append(g.release, make(chan struct{}))
	}
	return g
}

func (g *v060c4Gated) fn(_ context.Context, values []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	g.mu.Lock()
	i := g.count
	g.count++
	g.events = append(g.events, "start-"+string(rune('0'+i)))
	g.mu.Unlock()
	g.started <- i
	<-g.release[i]
	g.mu.Lock()
	g.events = append(g.events, "end-"+string(rune('0'+i)))
	g.mu.Unlock()
	g.ended <- i
	// The embedding follows the value, not the arrival index: parallel calls
	// reach the model in any order.
	pos := 0
	for j, v := range v060c4Values {
		if v == values[0] {
			pos = j
		}
	}
	return &types.EmbeddingsResult{Embeddings: [][]float64{v060c4Embeddings[pos]}, Responses: []types.EmbeddingResponse{v060c4Empty()}, Warnings: []types.Warning{}}, nil
}

func v060c4Wait(t *testing.T, ch chan int, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestV060Core4EmbedManyParallelCalls(t *testing.T) {
	run := func(t *testing.T, maxParallel int, startsBeforeRelease int) *v060c4Gated {
		g := newV060c4Gated()
		model := &v060c4ManyModel{max: 1, parallel: true, fn: g.fn}
		type out struct {
			res *EmbedManyResult
			err error
		}
		done := make(chan out, 1)
		go func() {
			res, err := EmbedMany(context.Background(), EmbedManyOptions{Model: model, Inputs: v060c4Values, MaxParallelCalls: maxParallel})
			done <- out{res, err}
		}()
		for i := 0; i < startsBeforeRelease; i++ {
			v060c4Wait(t, g.started, "a call to start")
		}
		// Release in index order, one end at a time.
		for i := 0; i < 3; i++ {
			if i == 2 && startsBeforeRelease == 2 {
				v060c4Wait(t, g.started, "the third call to start")
			}
			close(g.release[i])
			v060c4Wait(t, g.ended, "a call to end")
		}
		select {
		case o := <-done:
			if o.err != nil || !reflect.DeepEqual(o.res.Embeddings, v060c4Embeddings) {
				t.Fatalf("result = %v, %v", o.res, o.err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("EmbedMany did not return")
		}
		return g
	}

	// TS: packages/ai/src/embed/embed-many.test.ts :: model.supportsParallelCalls > should parallelize when true
	t.Run("parallelize when true", func(t *testing.T) {
		g := run(t, 0, 3)
		want := []string{"start-0", "start-1", "start-2", "end-0", "end-1", "end-2"}
		if !reflect.DeepEqual(g.events, want) {
			t.Fatalf("events = %v, want %v", g.events, want)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: model.supportsParallelCalls > should support maxParallelCalls
	t.Run("maxParallelCalls", func(t *testing.T) {
		g := run(t, 2, 2)
		want := []string{"start-0", "start-1", "end-0", "end-1", "start-2", "end-2"}
		if !reflect.DeepEqual(g.events, want) {
			t.Fatalf("events = %v, want %v", g.events, want)
		}
	})
}

// TS: packages/ai/src/embed/embed-many.test.ts :: model.supportsParallelCalls > should throw InvalidArgumentError when maxParallelCalls is %s
//
// Go: 0 is the unset default (unlimited), so only -1 can be passed; the 0 row
// of the TS it.each is not expressible.
func TestV060Core4EmbedManyInvalidMaxParallelCalls(t *testing.T) {
	model := &v060c4ManyModel{max: 1, parallel: true, fn: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
		t.Error("model must not be called")
		return nil, errors.New("unexpected call")
	}}
	_, err := v060c4Run(t, EmbedManyOptions{Model: model, Inputs: v060c4Values, MaxParallelCalls: -1})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || invalid.Field != "chunkSize" || invalid.Value != -1 ||
		invalid.Message != "chunkSize must be greater than 0" {
		t.Fatalf("error = %#v", err)
	}
}

func TestV060Core4EmbedManyResult(t *testing.T) {
	// TS: packages/ai/src/embed/embed-many.test.ts :: result.embedding > should generate embeddings
	t.Run("embeddings", func(t *testing.T) {
		res := v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values})
		if !reflect.DeepEqual(res.Embeddings, v060c4Embeddings) {
			t.Fatalf("embeddings = %v", res.Embeddings)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.embedding > should treat an infinite input byte budget as unlimited
	//
	// Go: Infinity is math.MaxInt (0 means no budget).
	t.Run("infinite byte budget", func(t *testing.T) {
		base := &v060c4ManyModel{max: 0, maxBytes: math.MaxInt, fn: func(_ context.Context, values []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			out := make([][]float64, len(values))
			for i, v := range values {
				out[i] = []float64{float64(len(v))}
			}
			return &types.EmbeddingsResult{Embeddings: out}, nil
		}}
		v060c4Must(t, EmbedManyOptions{Model: v060c4MaxBytesModel{base}, Inputs: []string{"a", "b"}})
		got := base.recorded()
		if len(got) != 1 || !reflect.DeepEqual(got[0].values, []string{"a", "b"}) {
			t.Fatalf("calls = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.responses > should include responses in the result
	t.Run("responses", func(t *testing.T) {
		var mu sync.Mutex
		n := 0
		bodies := []string{"first", "second", "third"}
		model := &v060c4ManyModel{max: 1, fn: func(_ context.Context, values []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			mu.Lock()
			i := n
			n++
			mu.Unlock()
			if !reflect.DeepEqual(values, []string{v060c4Values[i]}) {
				t.Errorf("call %d values = %q", i, values)
			}
			return &types.EmbeddingsResult{Embeddings: [][]float64{v060c4Embeddings[i]}, Warnings: []types.Warning{},
				Responses: []types.EmbeddingResponse{{Body: map[string]interface{}{bodies[i]: true}}}}, nil
		}}
		res := v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values})
		want := []types.EmbeddingResponse{
			{Body: map[string]interface{}{"first": true}},
			{Body: map[string]interface{}{"second": true}},
			{Body: map[string]interface{}{"third": true}},
		}
		if !reflect.DeepEqual(res.Responses, want) {
			t.Fatalf("responses = %#v", res.Responses)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.values > should include values in the result
	t.Run("values", func(t *testing.T) {
		res := v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values})
		if !reflect.DeepEqual(res.Values, v060c4Values) {
			t.Fatalf("values = %v", res.Values)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.usage > should include usage in the result
	t.Run("usage", func(t *testing.T) {
		var mu sync.Mutex
		n := 0
		model := &v060c4ManyModel{max: 2, fn: func(_ context.Context, values []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			mu.Lock()
			i := n
			n++
			mu.Unlock()
			usage := []float64{10, 20}[i]
			emb := v060c4Embeddings[:2]
			if i == 1 {
				emb = v060c4Embeddings[2:]
			}
			return &types.EmbeddingsResult{Embeddings: emb, Usage: types.EmbeddingUsage{Tokens: usage, Reported: true}, Warnings: []types.Warning{}}, nil
		}}
		res := v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values})
		if res.Usage.Tokens != 30 {
			t.Fatalf("usage = %+v, want tokens 30", res.Usage)
		}
	})
}

func TestV060Core4EmbedManyOptions(t *testing.T) {
	// TS: packages/ai/src/embed/embed-many.test.ts :: options.headers > should set headers
	t.Run("headers", func(t *testing.T) {
		model := &v060c4ManyModel{max: 5, fn: func(_ context.Context, _ []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			want := map[string]string{"custom-request-header": "request-header-value", "user-agent": version.UserAgent()}
			if !reflect.DeepEqual(opts.Headers, want) {
				t.Errorf("headers = %v", opts.Headers)
			}
			return &types.EmbeddingsResult{Embeddings: v060c4Embeddings, Warnings: []types.Warning{}}, nil
		}}
		res := v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values, Headers: map[string]string{"custom-request-header": "request-header-value"}})
		if !reflect.DeepEqual(res.Embeddings, v060c4Embeddings) {
			t.Fatalf("embeddings = %v", res.Embeddings)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.providerOptions > should pass provider options to model
	t.Run("provider options", func(t *testing.T) {
		model := &v060c4ManyModel{fn: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			return &types.EmbeddingsResult{Embeddings: [][]float64{{1, 2, 3}}, Warnings: []types.Warning{}}, nil
		}}
		po := map[string]interface{}{"aProvider": map[string]interface{}{"someKey": "someValue"}}
		v060c4Must(t, EmbedManyOptions{Model: model, Inputs: []string{"test-input"}, ProviderOptions: po})
		got := model.recorded()
		want := []v060c4ManyCall{{values: []string{"test-input"}, opts: provider.EmbedModelOptions{
			Headers: map[string]string{"user-agent": version.UserAgent()}, ProviderOptions: po}}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("doEmbed calls = %#v", got)
		}
	})

	values := []string{"aaa", "b", "b", "dd", "e"}
	content := []interface{}{"content-0", nil, "content-2", "content-3", nil}
	for _, tc := range []struct {
		name        string
		maxParallel int
		maxBytes    int
		ranges      [][2]int
	}{
		// TS: packages/ai/src/embed/embed-many.test.ts :: options.providerOptions > should align provider options across batches with limits %j
		{"maxParallelCalls 1", 1, 0, [][2]int{{0, 2}, {2, 4}, {4, 5}}},
		// TS: packages/ai/src/embed/embed-many.test.ts :: options.providerOptions > should align provider options across batches with limits %j
		{"maxParallelCalls 2", 2, 0, [][2]int{{0, 2}, {2, 4}, {4, 5}}},
		// TS: packages/ai/src/embed/embed-many.test.ts :: options.providerOptions > should align provider options across batches with limits %j
		{"maxParallelCalls Infinity", 0, 0, [][2]int{{0, 2}, {2, 4}, {4, 5}}},
		// TS: packages/ai/src/embed/embed-many.test.ts :: options.providerOptions > should align provider options across batches with limits %j
		{"maxParallelCalls 2 maxInputBytesPerCall 3", 2, 3, [][2]int{{0, 1}, {1, 3}, {3, 5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			providerOptions := map[string]interface{}{"aProvider": map[string]interface{}{"content": content}}
			var tmu sync.Mutex
			var transformed []provider.EmbeddingProviderOptionsTransformInput
			base := &v060c4ManyModel{max: 2, parallel: true, maxBytes: tc.maxBytes, fn: func(_ context.Context, vs []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
				out := make([][]float64, len(vs))
				for i, v := range vs {
					out[i] = []float64{float64(len(v))}
				}
				return &types.EmbeddingsResult{Embeddings: out, Warnings: []types.Warning{}}, nil
			}}
			model := v060c4TransformModel{v060c4ManyModel: base, transform: func(in provider.EmbeddingProviderOptionsTransformInput) map[string]interface{} {
				tmu.Lock()
				transformed = append(transformed, in)
				tmu.Unlock()
				slice := in.ProviderOptions["aProvider"].(map[string]interface{})["content"].([]interface{})[in.StartIndex:in.EndIndex]
				return map[string]interface{}{"aProvider": map[string]interface{}{"content": slice}}
			}}
			res := v060c4Must(t, EmbedManyOptions{Model: model, Inputs: values, ProviderOptions: providerOptions, MaxParallelCalls: tc.maxParallel})

			var wantIn []provider.EmbeddingProviderOptionsTransformInput
			var wantOpts []map[string]interface{}
			for _, r := range tc.ranges {
				wantIn = append(wantIn, provider.EmbeddingProviderOptionsTransformInput{ProviderOptions: providerOptions, Values: values, StartIndex: r[0], EndIndex: r[1]})
				wantOpts = append(wantOpts, map[string]interface{}{"aProvider": map[string]interface{}{"content": content[r[0]:r[1]]}})
			}
			if !reflect.DeepEqual(transformed, wantIn) {
				t.Fatalf("transformer calls = %#v", transformed)
			}
			// Parallel batches may reach the model in any order: match each
			// expected option set to one distinct call.
			calls := base.recorded()
			if len(calls) != len(wantOpts) {
				t.Fatalf("doEmbed calls = %d, want %d", len(calls), len(wantOpts))
			}
			used := make([]bool, len(calls))
			for _, want := range wantOpts {
				found := false
				for i, c := range calls {
					if !used[i] && reflect.DeepEqual(c.opts.ProviderOptions, want) {
						used[i], found = true, true
						break
					}
				}
				if !found {
					t.Fatalf("no doEmbed call with providerOptions %#v in %#v", want, calls)
				}
			}
			if !reflect.DeepEqual(res.Embeddings, [][]float64{{3}, {1}, {1}, {2}, {1}}) {
				t.Fatalf("embeddings = %v", res.Embeddings)
			}
		})
	}
}

func TestV060Core4EmbedManyProviderMetadata(t *testing.T) {
	// TS: packages/ai/src/embed/embed-many.test.ts :: result.providerMetadata > merges metadata for provider %s as an own property
	//
	// Go maps have no prototype: the prototype and hasOwn assertions are not
	// made; the merged content is compared as a map (Object.entries order is not
	// observable in Go).
	for _, name := range []string{"__proto__", "constructor", "toString"} {
		t.Run(name, func(t *testing.T) {
			metas := []map[string]interface{}{
				{"other": map[string]interface{}{}},
				{name: map[string]interface{}{"first": true}},
				{name: map[string]interface{}{"second": true}},
			}
			var mu sync.Mutex
			n := 0
			model := &v060c4ManyModel{max: 1, fn: func(_ context.Context, _ []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
				mu.Lock()
				i := n
				n++
				mu.Unlock()
				return &types.EmbeddingsResult{Embeddings: [][]float64{{float64(i + 1)}}, Warnings: []types.Warning{}, ProviderMetadata: metas[i]}, nil
			}}
			res := v060c4Must(t, EmbedManyOptions{Model: model, Inputs: []string{"a", "b", "c"}})
			want := map[string]interface{}{"other": map[string]interface{}{}, name: map[string]interface{}{"first": true, "second": true}}
			if !reflect.DeepEqual(res.ProviderMetadata, want) {
				t.Fatalf("providerMetadata = %#v", res.ProviderMetadata)
			}
		})
	}

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.providerMetadata > should include provider metadata when returned by the model
	t.Run("returned by the model", func(t *testing.T) {
		metadata := map[string]interface{}{"gateway": map[string]interface{}{"routing": map[string]interface{}{"resolvedProvider": "test-provider"}}}
		model := &v060c4ManyModel{max: 3, fn: v060c4Mock(t, types.EmbeddingUsage{}, v060c4Empty(), metadata, nil)}
		res := v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values})
		if !reflect.DeepEqual(res.ProviderMetadata, metadata) {
			t.Fatalf("providerMetadata = %#v", res.ProviderMetadata)
		}
	})
}

func v060c4ChunkWarnings() (types.Warning, types.Warning) {
	return types.Warning{Type: "other", Message: "Warning from call 1"}, types.Warning{Type: "unsupported", Feature: "dimensions"}
}

// v060c4TwoCalls returns a model of two calls (values 0-1, then 2) whose
// warnings are given (nil: the model returns no warnings, as a v2 model).
func v060c4TwoCalls(w1, w2 []types.Warning) *v060c4ManyModel {
	var mu sync.Mutex
	n := 0
	return &v060c4ManyModel{max: 2, fn: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
		mu.Lock()
		i := n
		n++
		mu.Unlock()
		if i == 0 {
			return &types.EmbeddingsResult{Embeddings: v060c4Embeddings[:2], Warnings: w1}, nil
		}
		return &types.EmbeddingsResult{Embeddings: v060c4Embeddings[2:], Warnings: w2}, nil
	}}
}

func TestV060Core4EmbedManyWarnings(t *testing.T) {
	var logMu sync.Mutex
	var logged []LogWarningsOptions
	SetLogWarnings(func(o LogWarningsOptions) {
		logMu.Lock()
		logged = append(logged, o)
		logMu.Unlock()
	})
	t.Cleanup(func() { SetLogWarnings(nil) })
	resetLogged := func() {
		logMu.Lock()
		logged = nil
		logMu.Unlock()
	}
	w1, w2 := v060c4ChunkWarnings()
	single := []types.Warning{{Type: "other", Message: "Setting is not supported"}}
	singleModel := func(w []types.Warning) *v060c4ManyModel {
		return &v060c4ManyModel{max: 0, fn: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			return &types.EmbeddingsResult{Embeddings: v060c4Embeddings, Warnings: w}, nil
		}}
	}

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.warnings > should include warnings in the result (single call path)
	t.Run("single call", func(t *testing.T) {
		res := v060c4Must(t, EmbedManyOptions{Model: singleModel(single), Inputs: v060c4Values})
		if !reflect.DeepEqual(res.Warnings, single) {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.warnings > should default missing v2 provider warnings to an empty array in the single call path
	//
	// Go has no v2 model type: a model that returns nil warnings is the equivalent.
	t.Run("v2 single call", func(t *testing.T) {
		res := v060c4Must(t, EmbedManyOptions{Model: singleModel(nil), Inputs: v060c4Values})
		if res.Warnings == nil || len(res.Warnings) != 0 {
			t.Fatalf("warnings = %#v, want []", res.Warnings)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.warnings > should aggregate warnings from multiple calls
	t.Run("aggregate", func(t *testing.T) {
		res := v060c4Must(t, EmbedManyOptions{Model: v060c4TwoCalls([]types.Warning{w1}, []types.Warning{w2}), Inputs: v060c4Values})
		if !reflect.DeepEqual(res.Warnings, []types.Warning{w1, w2}) {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: result.warnings > should default missing v2 provider warnings to an empty array in the chunked path
	t.Run("v2 chunked", func(t *testing.T) {
		res := v060c4Must(t, EmbedManyOptions{Model: v060c4TwoCalls(nil, nil), Inputs: v060c4Values})
		if res.Warnings == nil || len(res.Warnings) != 0 {
			t.Fatalf("warnings = %#v, want []", res.Warnings)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: logWarnings > should call logWarnings with the correct warnings (single call path)
	t.Run("logWarnings single call", func(t *testing.T) {
		resetLogged()
		v060c4Must(t, EmbedManyOptions{Model: singleModel(single), Inputs: v060c4Values})
		want := []LogWarningsOptions{{Warnings: single, Provider: "mock-provider", Model: "mock-model-id"}}
		if !reflect.DeepEqual(logged, want) {
			t.Fatalf("logWarnings calls = %#v", logged)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: logWarnings > should call logWarnings with aggregated warnings from multiple calls
	t.Run("logWarnings aggregated", func(t *testing.T) {
		resetLogged()
		v060c4Must(t, EmbedManyOptions{Model: v060c4TwoCalls([]types.Warning{w1}, []types.Warning{w2}), Inputs: v060c4Values})
		want := []LogWarningsOptions{{Warnings: []types.Warning{w1, w2}, Provider: "mock-provider", Model: "mock-model-id"}}
		if !reflect.DeepEqual(logged, want) {
			t.Fatalf("logWarnings calls = %#v", logged)
		}
	})
}

func TestV060Core4EmbedManyOnStart(t *testing.T) {
	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart > should send correct event information
	t.Run("event information", func(t *testing.T) {
		var got EmbedOnStartEvent
		v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, Telemetry: &TelemetrySettings{FunctionID: "test-function"},
			OnStart: func(e EmbedOnStartEvent) { got = e }})
		if got.CallID == "" || got.OperationID != "ai.embedMany" || got.Provider != "mock-provider" || got.ModelID != "mock-model-id" ||
			got.Dimensions != nil || got.MaxRetries != 2 || got.ProviderOptions != nil || got.RuntimeContext != nil ||
			!reflect.DeepEqual(got.Values, v060c4Values) ||
			!reflect.DeepEqual(got.Headers, map[string]string{"user-agent": version.UserAgent()}) {
			t.Fatalf("start event = %#v", got)
		}
	})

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

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart > should include telemetry fields
	t.Run("telemetry fields", func(t *testing.T) {
		called := false
		v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, Telemetry: settings("embed-many-fn"), OnStart: func(EmbedOnStartEvent) { called = true }})
		if !called {
			t.Fatal("onStart not called")
		}
		noTelemetryFields(t)
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart > should accept deprecated experimental_telemetry as an alias for telemetry
	t.Run("experimental telemetry alias", func(t *testing.T) {
		called := false
		v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, ExperimentalTelemetry: settings("embed-many-fn-deprecated"), OnStart: func(EmbedOnStartEvent) { called = true }})
		if !called {
			t.Fatal("onStart not called")
		}
		noTelemetryFields(t)
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart > should include model information
	t.Run("model information", func(t *testing.T) {
		var got EmbedOnStartEvent
		v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, OnStart: func(e EmbedOnStartEvent) { got = e }})
		if got.Provider != "mock-provider" || got.ModelID != "mock-model-id" || got.OperationID != "ai.embedMany" {
			t.Fatalf("start event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart > should be called before doEmbed
	t.Run("before doEmbed", func(t *testing.T) {
		var order []string
		model := &v060c4ManyModel{max: 5, fn: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			order = append(order, "doEmbed")
			return &types.EmbeddingsResult{Embeddings: v060c4Embeddings, Warnings: []types.Warning{}}, nil
		}}
		v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values, OnStart: func(EmbedOnStartEvent) { order = append(order, "onStart") }})
		if !reflect.DeepEqual(order, []string{"onStart", "doEmbed"}) {
			t.Fatalf("order = %v", order)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart > should not break embedding when callback throws
	t.Run("callback throws", func(t *testing.T) {
		res := v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, OnStart: func(EmbedOnStartEvent) { panic(errors.New("callback error")) }})
		if !reflect.DeepEqual(res.Embeddings, v060c4Embeddings) {
			t.Fatalf("embeddings = %v", res.Embeddings)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart > should include providerOptions and headers
	t.Run("provider options and headers", func(t *testing.T) {
		var got EmbedOnStartEvent
		v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, Headers: map[string]string{"x-custom": "header-value"},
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

func TestV060Core4EmbedManyOnEnd(t *testing.T) {
	SetLogWarnings(func(LogWarningsOptions) {})
	t.Cleanup(func() { SetLogWarnings(nil) })

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onEnd > should send correct event information (single call path)
	t.Run("event information", func(t *testing.T) {
		var got EmbedOnFinishEvent
		model := &v060c4ManyModel{max: 5, fn: v060c4Mock(t, types.EmbeddingUsage{Tokens: 10}, v060c4Empty(), nil, nil)}
		v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values, Telemetry: &TelemetrySettings{FunctionID: "test-function"},
			OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if got.CallID == "" || got.OperationID != "ai.embedMany" || got.Provider != "mock-provider" || got.ModelID != "mock-model-id" ||
			got.ProviderMetadata != nil || got.RuntimeContext != nil ||
			!reflect.DeepEqual(got.Value, v060c4Values) ||
			!reflect.DeepEqual(got.Embeddings, v060c4Embeddings) ||
			got.Usage.Tokens != 10 ||
			!reflect.DeepEqual(got.Warnings, []types.Warning{}) ||
			!reflect.DeepEqual(got.Responses, []types.EmbeddingResponse{v060c4Empty()}) {
			t.Fatalf("end event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onEnd > should send correct event information (chunked path)
	t.Run("chunked path", func(t *testing.T) {
		var got EmbedOnFinishEvent
		var mu sync.Mutex
		n := 0
		model := &v060c4ManyModel{max: 2, fn: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			mu.Lock()
			i := n
			n++
			mu.Unlock()
			if i == 0 {
				return &types.EmbeddingsResult{Embeddings: v060c4Embeddings[:2], Usage: types.EmbeddingUsage{Tokens: 10}, Responses: []types.EmbeddingResponse{v060c4Empty()}, Warnings: []types.Warning{}}, nil
			}
			return &types.EmbeddingsResult{Embeddings: v060c4Embeddings[2:], Usage: types.EmbeddingUsage{Tokens: 5}, Responses: []types.EmbeddingResponse{v060c4Empty()}, Warnings: []types.Warning{}}, nil
		}}
		v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values, OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if got.CallID == "" || got.OperationID != "ai.embedMany" || !reflect.DeepEqual(got.Embeddings, v060c4Embeddings) ||
			got.Usage.Tokens != 15 || !reflect.DeepEqual(got.Value, v060c4Values) || len(got.Responses) != 2 {
			t.Fatalf("end event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onEnd > should include embeddings and usage in event
	t.Run("embeddings and usage", func(t *testing.T) {
		var got EmbedOnFinishEvent
		model := &v060c4ManyModel{max: 5, fn: v060c4Mock(t, types.EmbeddingUsage{Tokens: 15}, v060c4Empty(), nil, nil)}
		v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values, OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if !reflect.DeepEqual(got.Embeddings, v060c4Embeddings) || got.Usage.Tokens != 15 || !reflect.DeepEqual(got.Value, v060c4Values) {
			t.Fatalf("end event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onEnd > should include model information
	t.Run("model information", func(t *testing.T) {
		var got EmbedOnFinishEvent
		v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if got.Provider != "mock-provider" || got.ModelID != "mock-model-id" || got.OperationID != "ai.embedMany" {
			t.Fatalf("end event = %#v", got)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onEnd > should include responses data
	t.Run("responses data", func(t *testing.T) {
		var got EmbedOnFinishEvent
		response := types.EmbeddingResponse{Headers: map[string]string{"x-resp": "val"}, Body: map[string]interface{}{"result": "ok"}}
		model := &v060c4ManyModel{max: 5, fn: v060c4Mock(t, types.EmbeddingUsage{}, response, nil, nil)}
		v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values, OnEnd: func(e EmbedOnFinishEvent) { got = e }})
		if !reflect.DeepEqual(got.Responses, []types.EmbeddingResponse{response}) {
			t.Fatalf("responses = %#v", got.Responses)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onEnd > should be called after doEmbed
	t.Run("after doEmbed", func(t *testing.T) {
		var order []string
		model := &v060c4ManyModel{max: 5, fn: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			order = append(order, "doEmbed")
			return &types.EmbeddingsResult{Embeddings: v060c4Embeddings, Warnings: []types.Warning{}}, nil
		}}
		v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values, OnEnd: func(EmbedOnFinishEvent) { order = append(order, "onEnd") }})
		if !reflect.DeepEqual(order, []string{"doEmbed", "onEnd"}) {
			t.Fatalf("order = %v", order)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onEnd > should not break embedding when callback throws
	t.Run("callback throws", func(t *testing.T) {
		res := v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, OnEnd: func(EmbedOnFinishEvent) { panic(errors.New("callback error")) }})
		if !reflect.DeepEqual(res.Embeddings, v060c4Embeddings) {
			t.Fatalf("embeddings = %v", res.Embeddings)
		}
	})
}

func TestV060Core4EmbedManyOnStartAndOnEnd(t *testing.T) {
	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart and onEnd together > should have consistent callId across both events
	t.Run("consistent callId", func(t *testing.T) {
		var start EmbedOnStartEvent
		var end EmbedOnFinishEvent
		v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values, OnStart: func(e EmbedOnStartEvent) { start = e }, OnEnd: func(e EmbedOnFinishEvent) { end = e }})
		if start.CallID == "" || start.CallID != end.CallID {
			t.Fatalf("callIds = %q, %q", start.CallID, end.CallID)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart and onEnd together > should call onStart before doEmbed and onEnd after
	t.Run("order", func(t *testing.T) {
		var order []string
		model := &v060c4ManyModel{max: 5, fn: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
			order = append(order, "doEmbed")
			return &types.EmbeddingsResult{Embeddings: v060c4Embeddings, Warnings: []types.Warning{}}, nil
		}}
		v060c4Must(t, EmbedManyOptions{Model: model, Inputs: v060c4Values,
			OnStart: func(EmbedOnStartEvent) { order = append(order, "onStart") },
			OnEnd:   func(EmbedOnFinishEvent) { order = append(order, "onEnd") }})
		if !reflect.DeepEqual(order, []string{"onStart", "doEmbed", "onEnd"}) {
			t.Fatalf("order = %v", order)
		}
	})

	// TS: packages/ai/src/embed/embed-many.test.ts :: options.onStart and onEnd together > should still call onEnd when onStart throws
	t.Run("onStart throws", func(t *testing.T) {
		endCalled := false
		res := v060c4Must(t, EmbedManyOptions{Model: v060c4Plain(t), Inputs: v060c4Values,
			OnStart: func(EmbedOnStartEvent) { panic(errors.New("start error")) },
			OnEnd:   func(EmbedOnFinishEvent) { endCalled = true }})
		if !reflect.DeepEqual(res.Embeddings, v060c4Embeddings) || !endCalled {
			t.Fatalf("embeddings = %v, onEnd called = %v", res.Embeddings, endCalled)
		}
	})
}
