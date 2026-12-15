//go:build tsportred

package middleware

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const core22DE = "packages/ai/src/middleware/default-embedding-settings-middleware.test.ts"

// core22DETransform calls the middleware's TransformParams directly, as the TS cases call
// middleware.transformParams. TS params {values:['hello world']}: the Go call options carry no values
// (they are the DoEmbed/DoEmbedMany argument), so only headers and providerOptions are set.
func core22DETransform(t *testing.T, settings, params *provider.EmbedModelOptions) *provider.EmbedModelOptions {
	t.Helper()
	mw := DefaultEmbeddingSettingsMiddleware(settings)
	res, err := mw.TransformParams(context.Background(), params, &testutil.MockEmbeddingModel{})
	if err != nil {
		t.Fatalf("TransformParams: %v", err)
	}
	return res
}

var core22Google = map[string]interface{}{"outputDimensionality": 512, "taskType": "SEMANTIC_SIMILARITY"}

// TS: packages/ai/src/middleware/default-embedding-settings-middleware.test.ts :: headers > should merge headers
func TestTSPortCore22DefaultEmbeddingHeadersMerge(t *testing.T) {
	res := core22DETransform(t,
		&provider.EmbedModelOptions{Headers: map[string]string{"X-Custom-Header": "test", "X-Another-Header": "test2"}},
		&provider.EmbedModelOptions{Headers: map[string]string{"X-Custom-Header": "test2"}})
	want := map[string]string{"X-Custom-Header": "test2", "X-Another-Header": "test2"}
	if !reflect.DeepEqual(res.Headers, want) {
		t.Fatalf("headers = %v, want %v", res.Headers, want)
	}
}

// TS: packages/ai/src/middleware/default-embedding-settings-middleware.test.ts :: headers > should handle empty default headers
func TestTSPortCore22DefaultEmbeddingHeadersEmptyDefault(t *testing.T) {
	res := core22DETransform(t,
		&provider.EmbedModelOptions{Headers: map[string]string{}},
		&provider.EmbedModelOptions{Headers: map[string]string{"X-Param-Header": "param"}})
	if want := map[string]string{"X-Param-Header": "param"}; !reflect.DeepEqual(res.Headers, want) {
		t.Fatalf("headers = %v, want %v", res.Headers, want)
	}
}

// TS: packages/ai/src/middleware/default-embedding-settings-middleware.test.ts :: headers > should handle empty param headers
func TestTSPortCore22DefaultEmbeddingHeadersEmptyParam(t *testing.T) {
	res := core22DETransform(t,
		&provider.EmbedModelOptions{Headers: map[string]string{"X-Default-Header": "default"}},
		&provider.EmbedModelOptions{Headers: map[string]string{}})
	if want := map[string]string{"X-Default-Header": "default"}; !reflect.DeepEqual(res.Headers, want) {
		t.Fatalf("headers = %v, want %v", res.Headers, want)
	}
}

// TS: packages/ai/src/middleware/default-embedding-settings-middleware.test.ts :: headers > should handle both headers being undefined
func TestTSPortCore22DefaultEmbeddingHeadersBothUnset(t *testing.T) {
	res := core22DETransform(t, &provider.EmbedModelOptions{}, &provider.EmbedModelOptions{})
	if res.Headers != nil {
		t.Fatalf("headers = %#v, want nil (unset)", res.Headers)
	}
}

// TS: packages/ai/src/middleware/default-embedding-settings-middleware.test.ts :: providerOptions > should handle empty default providerOptions
func TestTSPortCore22DefaultEmbeddingProviderOptionsEmptyDefault(t *testing.T) {
	res := core22DETransform(t,
		&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{}},
		&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"google": core22Google}})
	if want := map[string]interface{}{"google": core22Google}; !reflect.DeepEqual(res.ProviderOptions, want) {
		t.Fatalf("providerOptions = %v, want %v", res.ProviderOptions, want)
	}
}

// TS: packages/ai/src/middleware/default-embedding-settings-middleware.test.ts :: providerOptions > should handle empty param providerOptions
func TestTSPortCore22DefaultEmbeddingProviderOptionsEmptyParam(t *testing.T) {
	res := core22DETransform(t,
		&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"google": core22Google}},
		&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{}})
	if want := map[string]interface{}{"google": core22Google}; !reflect.DeepEqual(res.ProviderOptions, want) {
		t.Fatalf("providerOptions = %v, want %v", res.ProviderOptions, want)
	}
}

// TS: packages/ai/src/middleware/default-embedding-settings-middleware.test.ts :: providerOptions > should handle both providerOptions being undefined
func TestTSPortCore22DefaultEmbeddingProviderOptionsBothUnset(t *testing.T) {
	res := core22DETransform(t, &provider.EmbedModelOptions{}, &provider.EmbedModelOptions{})
	if res.ProviderOptions != nil {
		t.Fatalf("providerOptions = %#v, want nil (unset)", res.ProviderOptions)
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > should call transformParams middleware for doEmbed
func TestTSPortCore22WrapEmbeddingTransformParams(t *testing.T) {
	// TS params {values:[3 strings]} -> DoEmbedMany with the 3 values; the call options are the empty
	// options (values are the call argument in Go). "transformed: true" is carried by a header.
	var gotIn *provider.EmbedModelOptions
	var gotModel provider.EmbeddingModel
	var seen *provider.EmbedModelOptions
	mock := &testutil.MockEmbeddingModel{DoEmbedManyFunc: func(_ context.Context, _ []string, o *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
		seen = o
		return &types.EmbeddingsResult{}, nil
	}}
	mw := []*EmbeddingModelMiddleware{{TransformParams: func(_ context.Context, p *provider.EmbedModelOptions, m provider.EmbeddingModel) (*provider.EmbedModelOptions, error) {
		cp := *p
		gotIn, gotModel = p, m
		cp.Headers = map[string]string{"transformed": "true"}
		return &cp, nil
	}}}
	values := []string{"sunny day at the beach", "rainy afternoon in the city", "snowy night in the mountains"}
	params := &provider.EmbedModelOptions{}
	if _, err := WrapEmbeddingModel(mock, mw, nil, nil).DoEmbedMany(context.Background(), values, params); err != nil {
		t.Fatal(err)
	}
	if gotIn != params || gotModel == nil {
		t.Fatalf("transformParams called with params %p (want %p), model %v", gotIn, params, gotModel)
	}
	if seen == nil || !reflect.DeepEqual(seen.Headers, map[string]string{"transformed": "true"}) {
		t.Fatalf("model received %#v, want the transformed options", seen)
	}
	if !reflect.DeepEqual(mock.EmbedManyCalls, [][]string{values}) {
		t.Fatalf("model values = %v", mock.EmbedManyCalls)
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > multiple middlewares > should call multiple transformParams middlewares in sequence for doEmbed
func TestTSPortCore22WrapEmbeddingTransformParamsSequence(t *testing.T) {
	var in1, in2, seen *provider.EmbedModelOptions
	step := func(name string, record **provider.EmbedModelOptions) *EmbeddingModelMiddleware {
		return &EmbeddingModelMiddleware{TransformParams: func(_ context.Context, p *provider.EmbedModelOptions, _ provider.EmbeddingModel) (*provider.EmbedModelOptions, error) {
			*record = p
			cp := *p
			cp.Headers = map[string]string{}
			for k, v := range p.Headers {
				cp.Headers[k] = v
			}
			cp.Headers[name] = "true"
			return &cp, nil
		}}
	}
	mock := &testutil.MockEmbeddingModel{DoEmbedManyFunc: func(_ context.Context, _ []string, o *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
		seen = o
		return &types.EmbeddingsResult{}, nil
	}}
	params := &provider.EmbedModelOptions{}
	w := WrapEmbeddingModel(mock, []*EmbeddingModelMiddleware{step("transformationStep1", &in1), step("transformationStep2", &in2)}, nil, nil)
	if _, err := w.DoEmbedMany(context.Background(), []string{"a", "b", "c"}, params); err != nil {
		t.Fatal(err)
	}
	if in1 != params {
		t.Fatalf("first transformParams saw %#v, want the original params", in1)
	}
	if want := map[string]string{"transformationStep1": "true"}; in2 == nil || !reflect.DeepEqual(in2.Headers, want) {
		t.Fatalf("second transformParams saw %#v, want the first one's output %v", in2, want)
	}
	if want := map[string]string{"transformationStep1": "true", "transformationStep2": "true"}; seen == nil || !reflect.DeepEqual(seen.Headers, want) {
		t.Fatalf("model received %#v, want both steps %v", seen, want)
	}
}

// Go-specific (no TS row): TransformParams runs before TransformInput, for both entry points.
func TestCore22EmbeddingTransformParamsBeforeTransformInput(t *testing.T) {
	var order []string
	mock := &testutil.MockEmbeddingModel{}
	mw := []*EmbeddingModelMiddleware{{
		TransformParams: func(_ context.Context, p *provider.EmbedModelOptions, _ provider.EmbeddingModel) (*provider.EmbedModelOptions, error) {
			order = append(order, "params")
			return p, nil
		},
		TransformInput: func(_ context.Context, in string, _ provider.EmbeddingModel) (string, error) {
			order = append(order, "input:"+in)
			return in + "!", nil
		},
	}}
	w := WrapEmbeddingModel(mock, mw, nil, nil)
	if _, err := w.DoEmbed(context.Background(), "a", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := w.DoEmbedMany(context.Background(), []string{"b", "c"}, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"params", "input:a", "params", "input:b", "input:c"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if !reflect.DeepEqual(mock.EmbedCalls, []string{"a!"}) || !reflect.DeepEqual(mock.EmbedManyCalls, [][]string{{"b!", "c!"}}) {
		t.Fatalf("model saw %v %v", mock.EmbedCalls, mock.EmbedManyCalls)
	}
}

// Go-specific: a nil call-options pointer reaches TransformParams as empty options, never nil.
func TestCore22EmbeddingTransformParamsNilOptions(t *testing.T) {
	var got *provider.EmbedModelOptions
	mw := []*EmbeddingModelMiddleware{{TransformParams: func(_ context.Context, p *provider.EmbedModelOptions, _ provider.EmbeddingModel) (*provider.EmbedModelOptions, error) {
		got = p
		return p, nil
	}}}
	if _, err := WrapEmbeddingModel(&testutil.MockEmbeddingModel{}, mw, nil, nil).DoEmbed(context.Background(), "a", nil); err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("TransformParams received nil options")
	}
	// the default settings middleware applies its settings to a nil call too
	def := WrapEmbeddingModel(&testutil.MockEmbeddingModel{DoEmbedFunc: func(_ context.Context, _ string, o *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
		got = o
		return &types.EmbeddingResult{}, nil
	}}, []*EmbeddingModelMiddleware{DefaultEmbeddingSettingsMiddleware(&provider.EmbedModelOptions{Headers: map[string]string{"h": "d"}})}, nil, nil)
	if _, err := def.DoEmbed(context.Background(), "a", nil); err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Headers["h"] != "d" {
		t.Fatalf("model received %#v", got)
	}
}

// Go-specific: merging never writes into the defaults or the call options, and concurrent calls
// sharing one middleware do not race (run with -race).
func TestCore22DefaultEmbeddingSettingsNoMutationConcurrent(t *testing.T) {
	defaults := &provider.EmbedModelOptions{
		Headers:         map[string]string{"a": "d", "b": "d"},
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"x": 1, "nested": map[string]interface{}{"k": "d"}}},
	}
	wantDefaults := &provider.EmbedModelOptions{
		Headers:         map[string]string{"a": "d", "b": "d"},
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"x": 1, "nested": map[string]interface{}{"k": "d"}}},
	}
	call := &provider.EmbedModelOptions{
		Headers:         map[string]string{"a": "c"},
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"y": 2, "nested": map[string]interface{}{"k": "c"}}},
	}
	wantCall := &provider.EmbedModelOptions{
		Headers:         map[string]string{"a": "c"},
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"y": 2, "nested": map[string]interface{}{"k": "c"}}},
	}
	mw := DefaultEmbeddingSettingsMiddleware(defaults)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := mw.TransformParams(context.Background(), call, &testutil.MockEmbeddingModel{})
			if err != nil {
				t.Error(err)
				return
			}
			// the caller of the merged result may write into it
			res.Headers["w"] = "1"
			res.ProviderOptions["w"] = 1
			wantG := map[string]interface{}{"x": 1, "y": 2, "nested": map[string]interface{}{"k": "c"}}
			if !reflect.DeepEqual(res.ProviderOptions["google"], wantG) {
				t.Errorf("merged google = %v, want %v", res.ProviderOptions["google"], wantG)
			}
		}()
	}
	wg.Wait()
	if !reflect.DeepEqual(defaults, wantDefaults) {
		t.Fatalf("defaults mutated: %#v", defaults)
	}
	if !reflect.DeepEqual(call, wantCall) {
		t.Fatalf("call options mutated: %#v", call)
	}
	// defaults only / call only: the result is still its own map
	only := mw2(t, defaults, nil)
	only.Headers["w"] = "1"
	only.ProviderOptions["w"] = 1
	only2 := mw2(t, &provider.EmbedModelOptions{}, call)
	only2.Headers["w"] = "1"
	only2.ProviderOptions["w"] = 1
	if !reflect.DeepEqual(defaults, wantDefaults) || !reflect.DeepEqual(call, wantCall) {
		t.Fatalf("a result write reached the defaults %#v or the call %#v", defaults, call)
	}
}

func mw2(t *testing.T, settings, call *provider.EmbedModelOptions) *provider.EmbedModelOptions {
	t.Helper()
	r, err := DefaultEmbeddingSettingsMiddleware(settings).TransformParams(context.Background(), call, &testutil.MockEmbeddingModel{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Go-specific: only headers and providerOptions are defaults (the TS settings type); the call's
// other fields survive, and Dimensions of the settings is not applied.
func TestCore22DefaultEmbeddingSettingsOtherFields(t *testing.T) {
	d3, d9 := 3, 9
	res := core22DETransform(t, &provider.EmbedModelOptions{Dimensions: &d9}, &provider.EmbedModelOptions{Dimensions: &d3})
	if res.Dimensions == nil || *res.Dimensions != 3 {
		t.Fatalf("Dimensions = %v, want the call's 3", res.Dimensions)
	}
	res = core22DETransform(t, &provider.EmbedModelOptions{Dimensions: &d9}, &provider.EmbedModelOptions{})
	if res.Dimensions != nil {
		t.Fatalf("Dimensions = %v, want unset (not a default setting)", *res.Dimensions)
	}
}
