package middleware

import (
	"context"
	"io"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func core21StrPtr(s string) *string { return &s }

// core21URLModel is a mock language model that also reports supported URLs.
type core21URLModel struct {
	testutil.MockLanguageModel
	urls map[string][]string
}

func (m *core21URLModel) SupportedURLs() map[string][]string { return m.urls }

func core21HelloParams() *provider.GenerateOptions {
	return &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
	}}}
}

// core21Mark returns a transform that copies the params and sets header name=true (TS adds a boolean property).
func core21Mark(name string, calls *[]core21Call) func(context.Context, string, *provider.GenerateOptions, provider.LanguageModel) (*provider.GenerateOptions, error) {
	return func(_ context.Context, ty string, p *provider.GenerateOptions, m provider.LanguageModel) (*provider.GenerateOptions, error) {
		*calls = append(*calls, core21Call{name: name, ty: ty, params: p, model: m})
		c := *p
		c.Headers = map[string]string{}
		for k, v := range p.Headers {
			c.Headers[k] = v
		}
		c.Headers[name] = "true"
		return &c, nil
	}
}

type core21Call struct {
	name   string
	ty     string
	params *provider.GenerateOptions
	model  provider.LanguageModel
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > model property > should pass through by default
func TestTSPortCore21WrapLanguageModelModelIDPassThrough(t *testing.T) {
	w := WrapLanguageModel(&testutil.MockLanguageModel{ModelName: "test-model"}, []*LanguageModelMiddleware{{SpecificationVersion: "v3"}}, nil, nil)
	if w.ModelID() != "test-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > model property > should use middleware overrideModelId if provided
func TestTSPortCore21WrapLanguageModelOverrideModelID(t *testing.T) {
	mw := &LanguageModelMiddleware{OverrideModelID: func(provider.LanguageModel) string { return "override-model" }}
	w := WrapLanguageModel(&testutil.MockLanguageModel{ModelName: "test-model"}, []*LanguageModelMiddleware{mw}, nil, nil)
	if w.ModelID() != "override-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > model property > should use modelId parameter if provided
func TestTSPortCore21WrapLanguageModelModelIDParam(t *testing.T) {
	w := WrapLanguageModel(&testutil.MockLanguageModel{ModelName: "test-model"}, []*LanguageModelMiddleware{{}}, core21StrPtr("override-model"), nil)
	if w.ModelID() != "override-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > provider property > should pass through by default
func TestTSPortCore21WrapLanguageModelProviderPassThrough(t *testing.T) {
	w := WrapLanguageModel(&testutil.MockLanguageModel{ProviderName: "test-provider"}, []*LanguageModelMiddleware{{}}, nil, nil)
	if w.Provider() != "test-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > provider property > should use middleware overrideProvider if provided
func TestTSPortCore21WrapLanguageModelOverrideProvider(t *testing.T) {
	mw := &LanguageModelMiddleware{OverrideProvider: func(provider.LanguageModel) string { return "override-provider" }}
	w := WrapLanguageModel(&testutil.MockLanguageModel{ProviderName: "test-provider"}, []*LanguageModelMiddleware{mw}, nil, nil)
	if w.Provider() != "override-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > provider property > should use providerId parameter if provided
func TestTSPortCore21WrapLanguageModelProviderIDParam(t *testing.T) {
	w := WrapLanguageModel(&testutil.MockLanguageModel{ProviderName: "test-provider"}, []*LanguageModelMiddleware{{}}, nil, core21StrPtr("override-provider"))
	if w.Provider() != "override-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

func core21SupportedURLs(t *testing.T, w provider.LanguageModel) map[string][]string {
	t.Helper()
	s, ok := w.(interface{ SupportedURLs() map[string][]string })
	if !ok {
		t.Fatal("wrapped model has no SupportedURLs")
	}
	return s.SupportedURLs()
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > supportedUrls property > should pass through by default
func TestTSPortCore21WrapLanguageModelSupportedURLsPassThrough(t *testing.T) {
	urls := map[string][]string{"original/*": {`^https://.*$`}}
	w := WrapLanguageModel(&core21URLModel{urls: urls}, []*LanguageModelMiddleware{{}}, nil, nil)
	if got := core21SupportedURLs(t, w); !reflect.DeepEqual(got, urls) {
		t.Fatalf("SupportedURLs = %v", got)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > supportedUrls property > should use middleware overrideSupportedUrls if provided
func TestTSPortCore21WrapLanguageModelOverrideSupportedURLs(t *testing.T) {
	mw := &LanguageModelMiddleware{OverrideSupportedURLs: func(provider.LanguageModel) map[string][]string {
		return map[string][]string{"override/*": {`^https://.*$`}}
	}}
	w := WrapLanguageModel(&core21URLModel{urls: map[string][]string{"original/*": {`^https://.*$`}}}, []*LanguageModelMiddleware{mw}, nil, nil)
	if got := core21SupportedURLs(t, w); !reflect.DeepEqual(got, map[string][]string{"override/*": {`^https://.*$`}}) {
		t.Fatalf("SupportedURLs = %v", got)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > should call transformParams middleware for doGenerate
func TestTSPortCore21WrapLanguageModelTransformGenerate(t *testing.T) {
	mock := &testutil.MockLanguageModel{}
	var calls []core21Call
	w := WrapLanguageModel(mock, []*LanguageModelMiddleware{{TransformParams: core21Mark("transformed", &calls)}}, nil, nil)
	params := core21HelloParams()
	if _, err := w.DoGenerate(context.Background(), params); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if len(calls) != 1 || calls[0].ty != "generate" || calls[0].params != params || calls[0].model == nil {
		t.Fatalf("transform calls = %#v", calls)
	}
	if len(mock.GenerateCalls) != 1 || mock.GenerateCalls[0].Headers["transformed"] != "true" || !reflect.DeepEqual(mock.GenerateCalls[0].Prompt, params.Prompt) {
		t.Fatalf("model received %#v", mock.GenerateCalls)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > should call wrapGenerate middleware
func TestTSPortCore21WrapLanguageModelWrapGenerate(t *testing.T) {
	mock := &testutil.MockLanguageModel{}
	var gotParams *provider.GenerateOptions
	var gotModel provider.LanguageModel
	var haveFns bool
	mw := &LanguageModelMiddleware{WrapGenerate: func(_ context.Context, doGenerate func() (*types.GenerateResult, error), doStream func() (provider.TextStream, error), p *provider.GenerateOptions, m provider.LanguageModel) (*types.GenerateResult, error) {
		gotParams, gotModel, haveFns = p, m, doGenerate != nil && doStream != nil
		return doGenerate()
	}}
	w := WrapLanguageModel(mock, []*LanguageModelMiddleware{mw}, nil, nil)
	params := core21HelloParams()
	if _, err := w.DoGenerate(context.Background(), params); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if gotParams != params || gotModel != provider.LanguageModel(mock) || !haveFns {
		t.Fatalf("wrapGenerate args: params same %v, model is mock %v, functions %v", gotParams == params, gotModel == provider.LanguageModel(mock), haveFns)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > should call transformParams middleware for doStream
func TestTSPortCore21WrapLanguageModelTransformStream(t *testing.T) {
	mock := &testutil.MockLanguageModel{}
	var calls []core21Call
	w := WrapLanguageModel(mock, []*LanguageModelMiddleware{{TransformParams: core21Mark("transformed", &calls)}}, nil, nil)
	params := core21HelloParams()
	if _, err := w.DoStream(context.Background(), params); err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	if len(calls) != 1 || calls[0].ty != "stream" || calls[0].params != params || calls[0].model == nil {
		t.Fatalf("transform calls = %#v", calls)
	}
	if len(mock.StreamCalls) != 1 || mock.StreamCalls[0].Headers["transformed"] != "true" || !reflect.DeepEqual(mock.StreamCalls[0].Prompt, params.Prompt) {
		t.Fatalf("model received %#v", mock.StreamCalls)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > should call wrapStream middleware
func TestTSPortCore21WrapLanguageModelWrapStream(t *testing.T) {
	mock := &testutil.MockLanguageModel{}
	var gotParams *provider.GenerateOptions
	var gotModel provider.LanguageModel
	var haveFns bool
	mw := &LanguageModelMiddleware{WrapStream: func(_ context.Context, doGenerate func() (*types.GenerateResult, error), doStream func() (provider.TextStream, error), p *provider.GenerateOptions, m provider.LanguageModel) (provider.TextStream, error) {
		gotParams, gotModel, haveFns = p, m, doGenerate != nil && doStream != nil
		return doStream()
	}}
	w := WrapLanguageModel(mock, []*LanguageModelMiddleware{mw}, nil, nil)
	params := core21HelloParams()
	if _, err := w.DoStream(context.Background(), params); err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	if gotParams != params || gotModel != provider.LanguageModel(mock) || !haveFns {
		t.Fatalf("wrapStream args: params same %v, model is mock %v, functions %v", gotParams == params, gotModel == provider.LanguageModel(mock), haveFns)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > multiple middlewares > should call multiple transformParams middlewares in sequence for doGenerate
func TestTSPortCore21WrapLanguageModelMultiTransformGenerate(t *testing.T) {
	mock := &testutil.MockLanguageModel{}
	var calls []core21Call
	w := WrapLanguageModel(mock, []*LanguageModelMiddleware{
		{TransformParams: core21Mark("transformationStep1", &calls)}, {TransformParams: core21Mark("transformationStep2", &calls)},
	}, nil, nil)
	params := core21HelloParams()
	if _, err := w.DoGenerate(context.Background(), params); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if len(calls) != 2 || calls[0].name != "transformationStep1" || calls[0].params != params || calls[0].ty != "generate" || calls[0].model == nil {
		t.Fatalf("first transform call = %#v", calls)
	}
	if calls[1].ty != "generate" || calls[1].params.Headers["transformationStep1"] != "true" || len(calls[1].params.Headers) != 1 || calls[1].model == nil {
		t.Fatalf("second transform call params headers = %v", calls[1].params.Headers)
	}
	h := mock.GenerateCalls[0].Headers
	if h["transformationStep1"] != "true" || h["transformationStep2"] != "true" {
		t.Fatalf("model headers = %v", h)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > multiple middlewares > should call multiple transformParams middlewares in sequence for doStream
func TestTSPortCore21WrapLanguageModelMultiTransformStream(t *testing.T) {
	mock := &testutil.MockLanguageModel{}
	var calls []core21Call
	w := WrapLanguageModel(mock, []*LanguageModelMiddleware{
		{TransformParams: core21Mark("transformationStep1", &calls)}, {TransformParams: core21Mark("transformationStep2", &calls)},
	}, nil, nil)
	params := core21HelloParams()
	if _, err := w.DoStream(context.Background(), params); err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	if len(calls) != 2 || calls[0].params != params || calls[0].ty != "stream" || calls[0].model == nil {
		t.Fatalf("first transform call = %#v", calls)
	}
	if calls[1].ty != "stream" || calls[1].params.Headers["transformationStep1"] != "true" || calls[1].model != provider.LanguageModel(mock) {
		t.Fatalf("second transform call = %#v (model is mock: %v)", calls[1].params.Headers, calls[1].model == provider.LanguageModel(mock))
	}
	h := mock.StreamCalls[0].Headers
	if h["transformationStep1"] != "true" || h["transformationStep2"] != "true" {
		t.Fatalf("model headers = %v", h)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > multiple middlewares > should chain multiple wrapGenerate middlewares in the correct order
func TestTSPortCore21WrapLanguageModelChainWrapGenerate(t *testing.T) {
	mock := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{Text: "final generate result"}, nil
	}}
	wrap := func(name string) *LanguageModelMiddleware {
		return &LanguageModelMiddleware{WrapGenerate: func(_ context.Context, doGenerate func() (*types.GenerateResult, error), _ func() (provider.TextStream, error), _ *provider.GenerateOptions, _ provider.LanguageModel) (*types.GenerateResult, error) {
			r, err := doGenerate()
			if err != nil {
				return nil, err
			}
			return &types.GenerateResult{Text: name + "(" + r.Text + ")"}, nil
		}}
	}
	w := WrapLanguageModel(mock, []*LanguageModelMiddleware{wrap("wrapGenerate1"), wrap("wrapGenerate2")}, nil, nil)
	r, err := w.DoGenerate(context.Background(), core21HelloParams())
	if err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if r.Text != "wrapGenerate1(wrapGenerate2(final generate result))" {
		t.Fatalf("result = %q", r.Text)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > multiple middlewares > should chain multiple wrapStream middlewares in the correct order
func TestTSPortCore21WrapLanguageModelChainWrapStream(t *testing.T) {
	mock := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "final stream result"}}), nil
	}}
	wrap := func(name string) *LanguageModelMiddleware {
		return &LanguageModelMiddleware{WrapStream: func(_ context.Context, _ func() (*types.GenerateResult, error), doStream func() (provider.TextStream, error), _ *provider.GenerateOptions, _ provider.LanguageModel) (provider.TextStream, error) {
			inner, err := doStream()
			if err != nil {
				return nil, err
			}
			c, err := inner.Next()
			if err != nil && err != io.EOF {
				return nil, err
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: name + "(" + c.Text + ")"}}), nil
		}}
	}
	w := WrapLanguageModel(mock, []*LanguageModelMiddleware{wrap("wrapStream1"), wrap("wrapStream2")}, nil, nil)
	s, err := w.DoStream(context.Background(), core21HelloParams())
	if err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	c, err := s.Next()
	if err != nil || c.Text != "wrapStream1(wrapStream2(final stream result))" {
		t.Fatalf("result = %#v err %v", c, err)
	}
}

// TS: packages/ai/src/middleware/wrap-language-model.test.ts :: wrapLanguageModel > multiple middlewares > should not mutate the middleware array argument
func TestTSPortCore21WrapLanguageModelNoMutateMiddlewares(t *testing.T) {
	m1, m2 := &LanguageModelMiddleware{SpecificationVersion: "v3"}, &LanguageModelMiddleware{SpecificationVersion: "v3"}
	mws := []*LanguageModelMiddleware{m1, m2}
	WrapLanguageModel(&testutil.MockLanguageModel{}, mws, nil, nil)
	if len(mws) != 2 || mws[0] != m1 || mws[1] != m2 {
		t.Fatalf("middleware slice mutated: %v", mws)
	}
}
