package middleware

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core21CapEmbed is a mock embedding model with the two experimental optional capabilities.
type core21CapEmbed struct {
	testutil.MockEmbeddingModel
	maxBytes int
	tcalls   int
}

func (m *core21CapEmbed) MaxInputBytesPerCall() int { return m.maxBytes }
func (m *core21CapEmbed) TransformEmbeddingProviderOptions(_ context.Context, in provider.EmbeddingProviderOptionsTransformInput) (map[string]interface{}, error) {
	m.tcalls++
	return map[string]interface{}{"transformedBy": "model"}, nil
}

func core21EmbMW() []*EmbeddingModelMiddleware {
	return []*EmbeddingModelMiddleware{{SpecificationVersion: "v4"}}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > model property > should pass through by default
func TestTSPortCore21WrapEmbeddingModelIDPassThrough(t *testing.T) {
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{ModelName: "test-model"}, core21EmbMW(), nil, nil)
	if w.ModelID() != "test-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > model property > should use middleware overrideModelId if provided
func TestTSPortCore21WrapEmbeddingModelOverrideModelID(t *testing.T) {
	mw := []*EmbeddingModelMiddleware{{OverrideModelID: func(provider.EmbeddingModel) string { return "override-model" }}}
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{ModelName: "test-model"}, mw, nil, nil)
	if w.ModelID() != "override-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > model property > should use modelId parameter if provided
func TestTSPortCore21WrapEmbeddingModelIDParam(t *testing.T) {
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{ModelName: "test-model"}, core21EmbMW(), core21StrPtr("override-model"), nil)
	if w.ModelID() != "override-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > provider property > should pass through by default
func TestTSPortCore21WrapEmbeddingProviderPassThrough(t *testing.T) {
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{ProviderName: "test-provider"}, core21EmbMW(), nil, nil)
	if w.Provider() != "test-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > provider property > should use middleware overrideProvider if provided
func TestTSPortCore21WrapEmbeddingOverrideProvider(t *testing.T) {
	mw := []*EmbeddingModelMiddleware{{OverrideProvider: func(provider.EmbeddingModel) string { return "override-provider" }}}
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{ProviderName: "test-provider"}, mw, nil, nil)
	if w.Provider() != "override-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > provider property > should use providerId parameter if provided
func TestTSPortCore21WrapEmbeddingProviderIDParam(t *testing.T) {
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{ProviderName: "test-provider"}, core21EmbMW(), nil, core21StrPtr("override-provider"))
	if w.Provider() != "override-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > maxEmbeddingsPerCall property > should pass through by default
func TestTSPortCore21WrapEmbeddingMaxPerCallPassThrough(t *testing.T) {
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{MaxBatchSize: 2}, core21EmbMW(), nil, nil)
	if got := w.MaxEmbeddingsPerCall(); got != 2 {
		t.Fatalf("MaxEmbeddingsPerCall = %d", got)
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > maxEmbeddingsPerCall property > should use middleware overrideSupportedUrls if provided
func TestTSPortCore21WrapEmbeddingMaxPerCallOverride(t *testing.T) {
	// The TS title says overrideSupportedUrls; the case sets overrideMaxEmbeddingsPerCall: () => 3.
	mw := []*EmbeddingModelMiddleware{{OverrideMaxEmbeddingsPerCall: func(provider.EmbeddingModel) int { return 3 }}}
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{MaxBatchSize: 2}, mw, nil, nil)
	if got := w.MaxEmbeddingsPerCall(); got != 3 {
		t.Fatalf("MaxEmbeddingsPerCall = %d", got)
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > max input bytes per call capability > should pass through by default
func TestTSPortCore21WrapEmbeddingMaxInputBytesPassThrough(t *testing.T) {
	w := WrapEmbeddingModel(&core21CapEmbed{maxBytes: 2}, core21EmbMW(), nil, nil)
	c, ok := w.(provider.EmbeddingModelMaxInputBytesPerCall)
	if !ok || c.MaxInputBytesPerCall() != 2 {
		t.Fatalf("MaxInputBytesPerCall not passed through (capability present: %v)", ok)
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > provider options transformer capability > should pass through by default
func TestTSPortCore21WrapEmbeddingProviderOptionsTransformerPassThrough(t *testing.T) {
	// TS asserts the wrapped model exposes the same transformer function (toBe); Go asserts the
	// wrapped model's transformer is the model's own: calling it reaches the model once and returns its result.
	m := &core21CapEmbed{}
	w := WrapEmbeddingModel(m, core21EmbMW(), nil, nil)
	tr, ok := w.(provider.EmbeddingModelProviderOptionsTransformer)
	if !ok {
		t.Fatal("wrapped model lacks the provider options transformer")
	}
	got, err := tr.TransformEmbeddingProviderOptions(context.Background(), provider.EmbeddingProviderOptionsTransformInput{})
	if err != nil || m.tcalls != 1 || !reflect.DeepEqual(got, map[string]interface{}{"transformedBy": "model"}) {
		t.Fatalf("got %v err %v, model transformer calls %d", got, err, m.tcalls)
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > supportsParallelCalls property > should pass through by default
func TestTSPortCore21WrapEmbeddingParallelPassThrough(t *testing.T) {
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{ParallelSupport: true}, core21EmbMW(), nil, nil)
	if !w.SupportsParallelCalls() {
		t.Fatal("SupportsParallelCalls = false, want true")
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > supportsParallelCalls property > should use middleware overrideSupportsParallelCalls if provided
func TestTSPortCore21WrapEmbeddingParallelOverride(t *testing.T) {
	mw := []*EmbeddingModelMiddleware{{OverrideSupportsParallelCalls: func(provider.EmbeddingModel) bool { return true }}}
	w := WrapEmbeddingModel(&testutil.MockEmbeddingModel{ParallelSupport: false}, mw, nil, nil)
	if !w.SupportsParallelCalls() {
		t.Fatal("SupportsParallelCalls = false, want true")
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > should call wrapEmbed middleware
func TestTSPortCore21WrapEmbeddingWrapEmbed(t *testing.T) {
	// Go idiom: WrapEmbed receives the single input string (DoEmbed takes one value); TS passes the
	// call options {values}. Asserted: doEmbed function, the input, and the original model.
	mock := &testutil.MockEmbeddingModel{}
	var gotInput string
	var gotModel provider.EmbeddingModel
	var haveFn bool
	mw := []*EmbeddingModelMiddleware{{WrapEmbed: func(_ context.Context, doEmbed func() (*types.EmbeddingResult, error), input string, m provider.EmbeddingModel) (*types.EmbeddingResult, error) {
		gotInput, gotModel, haveFn = input, m, doEmbed != nil
		return doEmbed()
	}}}
	w := WrapEmbeddingModel(mock, mw, nil, nil)
	if _, err := w.DoEmbed(context.Background(), "sunny day at the beach", nil); err != nil {
		t.Fatalf("DoEmbed: %v", err)
	}
	if gotInput != "sunny day at the beach" || gotModel != provider.EmbeddingModel(mock) || !haveFn {
		t.Fatalf("wrapEmbed args: input %q, model is mock %v, doEmbed %v", gotInput, gotModel == provider.EmbeddingModel(mock), haveFn)
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > multiple middlewares > should chain multiple wrapEmbed middlewares in the correct order
func TestTSPortCore21WrapEmbeddingChainWrapEmbed(t *testing.T) {
	// TS returns nested strings from doEmbed; the Go result is structured, so the nesting is asserted as
	// the order of entry and exit of the two wrappers (wrapEmbed1 outermost).
	mock := &testutil.MockEmbeddingModel{DoEmbedFunc: func(context.Context, string, *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
		return &types.EmbeddingResult{Embedding: []float64{1}}, nil
	}}
	var order []string
	wrap := func(name string) *EmbeddingModelMiddleware {
		return &EmbeddingModelMiddleware{WrapEmbed: func(_ context.Context, doEmbed func() (*types.EmbeddingResult, error), _ string, _ provider.EmbeddingModel) (*types.EmbeddingResult, error) {
			order = append(order, name+" in")
			r, err := doEmbed()
			order = append(order, name+" out")
			return r, err
		}}
	}
	w := WrapEmbeddingModel(mock, []*EmbeddingModelMiddleware{wrap("wrapEmbed1"), wrap("wrapEmbed2")}, nil, nil)
	if _, err := w.DoEmbed(context.Background(), "x", nil); err != nil {
		t.Fatalf("DoEmbed: %v", err)
	}
	want := []string{"wrapEmbed1 in", "wrapEmbed2 in", "wrapEmbed2 out", "wrapEmbed1 out"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v (wrapEmbed1 outermost: wrapEmbed1(wrapEmbed2(result)))", order, want)
	}
}

// TS: packages/ai/src/middleware/wrap-embedding-model.test.ts :: wrapEmbeddingModel > multiple middlewares > should not mutate the middleware array argument
func TestTSPortCore21WrapEmbeddingNoMutateMiddlewares(t *testing.T) {
	m1, m2 := &EmbeddingModelMiddleware{SpecificationVersion: "v4"}, &EmbeddingModelMiddleware{SpecificationVersion: "v4"}
	mws := []*EmbeddingModelMiddleware{m1, m2}
	WrapEmbeddingModel(&testutil.MockEmbeddingModel{}, mws, nil, nil)
	if len(mws) != 2 || mws[0] != m1 || mws[1] != m2 {
		t.Fatalf("middleware slice mutated: %v", mws)
	}
}
