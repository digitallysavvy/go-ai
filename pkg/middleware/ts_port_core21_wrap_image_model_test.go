package middleware

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func core21BoolPtr(b bool) *bool { return &b }

func core21ImageParams() *provider.ImageGenerateOptions {
	n := 1
	return &provider.ImageGenerateOptions{Prompt: "original", N: &n, ProviderOptions: map[string]interface{}{}}
}

// core21ImageMock records the options of every DoGenerate call.
func core21ImageMock(captured *[]*provider.ImageGenerateOptions) *testutil.MockImageModel {
	return &testutil.MockImageModel{DoGenerateFunc: func(_ context.Context, o *provider.ImageGenerateOptions) (*types.ImageResult, error) {
		*captured = append(*captured, o)
		return &types.ImageResult{MimeType: "result"}, nil
	}}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > model property > should pass through by default
func TestTSPortCore21WrapImageModelModelIDPassThrough(t *testing.T) {
	w := WrapImageModel(&testutil.MockImageModel{ModelName: "test-model"}, []*ImageModelMiddleware{{SpecificationVersion: "v4"}}, nil, nil)
	if w.ModelID() != "test-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > model property > should use middleware overrideModelId if provided
func TestTSPortCore21WrapImageModelOverrideModelID(t *testing.T) {
	mw := &ImageModelMiddleware{OverrideModelID: func(provider.ImageModel) string { return "override-model" }}
	w := WrapImageModel(&testutil.MockImageModel{ModelName: "test-model"}, []*ImageModelMiddleware{mw}, nil, nil)
	if w.ModelID() != "override-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > model property > should use modelId parameter if provided
func TestTSPortCore21WrapImageModelModelIDParam(t *testing.T) {
	w := WrapImageModel(&testutil.MockImageModel{ModelName: "test-model"}, []*ImageModelMiddleware{{}}, core21StrPtr("override-model"), nil)
	if w.ModelID() != "override-model" {
		t.Fatalf("ModelID = %q", w.ModelID())
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > provider property > should pass through by default
func TestTSPortCore21WrapImageModelProviderPassThrough(t *testing.T) {
	w := WrapImageModel(&testutil.MockImageModel{ProviderName: "test-provider"}, []*ImageModelMiddleware{{}}, nil, nil)
	if w.Provider() != "test-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > provider property > should use middleware overrideProvider if provided
func TestTSPortCore21WrapImageModelOverrideProvider(t *testing.T) {
	mw := &ImageModelMiddleware{OverrideProvider: func(provider.ImageModel) string { return "override-provider" }}
	w := WrapImageModel(&testutil.MockImageModel{ProviderName: "test-provider"}, []*ImageModelMiddleware{mw}, nil, nil)
	if w.Provider() != "override-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > provider property > should use providerId parameter if provided
func TestTSPortCore21WrapImageModelProviderIDParam(t *testing.T) {
	w := WrapImageModel(&testutil.MockImageModel{ProviderName: "test-provider"}, []*ImageModelMiddleware{{}}, nil, core21StrPtr("override-provider"))
	if w.Provider() != "override-provider" {
		t.Fatalf("Provider = %q", w.Provider())
	}
}

func core21MaxImages(t *testing.T, m provider.ImageModel) int {
	t.Helper()
	x, ok := m.(interface{ MaxImagesPerCall() int })
	if !ok {
		t.Fatal("wrapped image model has no MaxImagesPerCall")
	}
	return x.MaxImagesPerCall()
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > maxImagesPerCall property > should pass through by default
func TestTSPortCore21WrapImageModelMaxImagesPassThrough(t *testing.T) {
	w := WrapImageModel(&testutil.MockImageModel{MaxImages: 2}, []*ImageModelMiddleware{{}}, nil, nil)
	if got := core21MaxImages(t, w); got != 2 {
		t.Fatalf("MaxImagesPerCall = %d", got)
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > maxImagesPerCall property > should use middleware overrideMaxImagesPerCall if provided
func TestTSPortCore21WrapImageModelOverrideMaxImages(t *testing.T) {
	mw := &ImageModelMiddleware{OverrideMaxImagesPerCall: func(provider.ImageModel) int { return 3 }}
	w := WrapImageModel(&testutil.MockImageModel{MaxImages: 2}, []*ImageModelMiddleware{mw}, nil, nil)
	if got := core21MaxImages(t, w); got != 3 {
		t.Fatalf("MaxImagesPerCall = %d", got)
	}
}

func core21ImageCaps(w provider.ImageModel) (file, mask *bool) {
	return provider.ImageModelSupportsFileInputs(w), provider.ImageModelSupportsMaskInputs(w)
}

func core21CapsEqual(t *testing.T, gotFile, gotMask, wantFile, wantMask *bool) {
	t.Helper()
	if !reflect.DeepEqual(gotFile, wantFile) || !reflect.DeepEqual(gotMask, wantMask) {
		t.Fatalf("file = %v mask = %v, want file = %v mask = %v", gotFile, gotMask, wantFile, wantMask)
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > image editing capabilities > should preserve asynchronously resolved unknown capabilities
func TestTSPortCore21WrapImageModelCapabilitiesAsyncUnknown(t *testing.T) {
	// Go resolves capabilities synchronously (no promises); the model reports unknown (nil) for both,
	// so only the preserved-unknown result is asserted, not the promise resolution.
	w := WrapImageModel(&testutil.MockImageModel{SupportsFiles: nil, SupportsMasks: nil}, []*ImageModelMiddleware{{SpecificationVersion: "v4"}}, nil, nil)
	f, m := core21ImageCaps(w)
	core21CapsEqual(t, f, m, nil, nil)
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > image editing capabilities > should allow asynchronous overrides to mark support as unknown
func TestTSPortCore21WrapImageModelCapabilitiesOverrideUnknownAsync(t *testing.T) {
	// Go overrides are synchronous; an override returning nil is the unknown result of the TS async override.
	mw := &ImageModelMiddleware{
		OverrideSupportsFileInputs: func(provider.ImageModel) *bool { return nil },
		OverrideSupportsMaskInputs: func(provider.ImageModel) *bool { return nil },
	}
	w := WrapImageModel(&testutil.MockImageModel{SupportsFiles: core21BoolPtr(true), SupportsMasks: core21BoolPtr(false)}, []*ImageModelMiddleware{mw}, nil, nil)
	f, m := core21ImageCaps(w)
	core21CapsEqual(t, f, m, nil, nil)
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > image editing capabilities > should pass through capabilities by default
func TestTSPortCore21WrapImageModelCapabilitiesPassThrough(t *testing.T) {
	w := WrapImageModel(&testutil.MockImageModel{SupportsFiles: core21BoolPtr(true), SupportsMasks: core21BoolPtr(false)}, []*ImageModelMiddleware{{SpecificationVersion: "v4"}}, nil, nil)
	f, m := core21ImageCaps(w)
	core21CapsEqual(t, f, m, core21BoolPtr(true), core21BoolPtr(false))
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > image editing capabilities > should use middleware capability overrides
func TestTSPortCore21WrapImageModelCapabilitiesOverrides(t *testing.T) {
	mw := &ImageModelMiddleware{
		OverrideSupportsFileInputs: func(provider.ImageModel) *bool { return core21BoolPtr(true) },
		OverrideSupportsMaskInputs: func(provider.ImageModel) *bool { return core21BoolPtr(true) },
	}
	w := WrapImageModel(&testutil.MockImageModel{SupportsFiles: core21BoolPtr(false), SupportsMasks: core21BoolPtr(false)}, []*ImageModelMiddleware{mw}, nil, nil)
	f, m := core21ImageCaps(w)
	core21CapsEqual(t, f, m, core21BoolPtr(true), core21BoolPtr(true))
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > image editing capabilities > should allow middleware to override known capabilities to unknown
func TestTSPortCore21WrapImageModelCapabilitiesKnownToUnknown(t *testing.T) {
	mw := &ImageModelMiddleware{
		OverrideSupportsFileInputs: func(provider.ImageModel) *bool { return nil },
		OverrideSupportsMaskInputs: func(provider.ImageModel) *bool { return nil },
	}
	w := WrapImageModel(&testutil.MockImageModel{SupportsFiles: core21BoolPtr(true), SupportsMasks: core21BoolPtr(false)}, []*ImageModelMiddleware{mw}, nil, nil)
	f, m := core21ImageCaps(w)
	core21CapsEqual(t, f, m, nil, nil)
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > image editing capabilities > should preserve unknown capabilities
func TestTSPortCore21WrapImageModelCapabilitiesPreserveUnknown(t *testing.T) {
	w := WrapImageModel(&testutil.MockImageModel{}, []*ImageModelMiddleware{{SpecificationVersion: "v4"}}, nil, nil)
	f, m := core21ImageCaps(w)
	core21CapsEqual(t, f, m, nil, nil)
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > should call transformParams middleware for doGenerate
func TestTSPortCore21WrapImageModelTransformParams(t *testing.T) {
	var captured []*provider.ImageGenerateOptions
	mock := core21ImageMock(&captured)
	var seen []*provider.ImageGenerateOptions
	var seenModel provider.ImageModel
	mw := &ImageModelMiddleware{TransformParams: func(_ context.Context, p *provider.ImageGenerateOptions, m provider.ImageModel) (*provider.ImageGenerateOptions, error) {
		seen = append(seen, p)
		seenModel = m
		c := *p
		c.Prompt = "transformed"
		return &c, nil
	}}
	w := WrapImageModel(mock, []*ImageModelMiddleware{mw}, nil, nil)
	params := core21ImageParams()
	if _, err := w.DoGenerate(context.Background(), params); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if len(seen) != 1 || seen[0] != params || seenModel == nil {
		t.Fatalf("transform calls = %d", len(seen))
	}
	want := core21ImageParams()
	want.Prompt = "transformed"
	if len(captured) != 1 || !reflect.DeepEqual(captured[0], want) {
		t.Fatalf("model received %#v, want %#v", captured, want)
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > should call wrapGenerate middleware
func TestTSPortCore21WrapImageModelWrapGenerate(t *testing.T) {
	var captured []*provider.ImageGenerateOptions
	mock := core21ImageMock(&captured)
	var gotParams *provider.ImageGenerateOptions
	var gotModel provider.ImageModel
	var haveFn bool
	mw := &ImageModelMiddleware{WrapGenerate: func(_ context.Context, doGenerate func() (*types.ImageResult, error), p *provider.ImageGenerateOptions, m provider.ImageModel) (*types.ImageResult, error) {
		gotParams, gotModel, haveFn = p, m, doGenerate != nil
		return doGenerate()
	}}
	w := WrapImageModel(mock, []*ImageModelMiddleware{mw}, nil, nil)
	params := core21ImageParams()
	if _, err := w.DoGenerate(context.Background(), params); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if gotParams != params || gotModel != provider.ImageModel(mock) || !haveFn {
		t.Fatalf("wrapGenerate args: params same %v, model is mock %v, doGenerate %v", gotParams == params, gotModel == provider.ImageModel(mock), haveFn)
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > multiple middlewares > should call multiple transformParams middlewares in sequence for doGenerate
func TestTSPortCore21WrapImageModelMultiTransform(t *testing.T) {
	var captured []*provider.ImageGenerateOptions
	mock := core21ImageMock(&captured)
	var seen1, seen2 *provider.ImageGenerateOptions
	mark := func(name string, seen **provider.ImageGenerateOptions) *ImageModelMiddleware {
		return &ImageModelMiddleware{TransformParams: func(_ context.Context, p *provider.ImageGenerateOptions, _ provider.ImageModel) (*provider.ImageGenerateOptions, error) {
			*seen = p
			c := *p
			c.ProviderOptions = map[string]interface{}{}
			for k, v := range p.ProviderOptions {
				c.ProviderOptions[k] = v
			}
			c.ProviderOptions[name] = true
			return &c, nil
		}}
	}
	w := WrapImageModel(mock, []*ImageModelMiddleware{mark("transformationStep1", &seen1), mark("transformationStep2", &seen2)}, nil, nil)
	params := core21ImageParams()
	if _, err := w.DoGenerate(context.Background(), params); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if seen1 != params {
		t.Fatalf("first transform did not receive the original params")
	}
	if !reflect.DeepEqual(seen2.ProviderOptions, map[string]interface{}{"transformationStep1": true}) || seen2.Prompt != "original" {
		t.Fatalf("second transform params = %#v", seen2)
	}
	po := captured[0].ProviderOptions
	if po["transformationStep1"] != true || po["transformationStep2"] != true {
		t.Fatalf("model providerOptions = %v", po)
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > multiple middlewares > should chain multiple wrapGenerate middlewares in the correct order
func TestTSPortCore21WrapImageModelChainWrapGenerate(t *testing.T) {
	var captured []*provider.ImageGenerateOptions
	mock := core21ImageMock(&captured)
	// TS records `wrapped` on the result; Go's ImageResult has no free-form field, so MimeType carries
	// the same string (initial "result").
	wrap := func(name string) *ImageModelMiddleware {
		return &ImageModelMiddleware{WrapGenerate: func(_ context.Context, doGenerate func() (*types.ImageResult, error), _ *provider.ImageGenerateOptions, _ provider.ImageModel) (*types.ImageResult, error) {
			r, err := doGenerate()
			if err != nil {
				return nil, err
			}
			c := *r
			c.MimeType = name + "(" + r.MimeType + ")"
			return &c, nil
		}}
	}
	w := WrapImageModel(mock, []*ImageModelMiddleware{wrap("wrapGenerate1"), wrap("wrapGenerate2")}, nil, nil)
	r, err := w.DoGenerate(context.Background(), core21ImageParams())
	if err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if r.MimeType != "wrapGenerate1(wrapGenerate2(result))" {
		t.Fatalf("result = %q", r.MimeType)
	}
}

// TS: packages/ai/src/middleware/wrap-image-model.test.ts :: wrapImageModel > multiple middlewares > should not mutate the middleware array argument
func TestTSPortCore21WrapImageModelNoMutateMiddlewares(t *testing.T) {
	m1, m2 := &ImageModelMiddleware{SpecificationVersion: "v4"}, &ImageModelMiddleware{SpecificationVersion: "v4"}
	mws := []*ImageModelMiddleware{m1, m2}
	WrapImageModel(&testutil.MockImageModel{}, mws, nil, nil)
	if len(mws) != 2 || mws[0] != m1 || mws[1] != m2 {
		t.Fatalf("middleware slice mutated: %v", mws)
	}
}
