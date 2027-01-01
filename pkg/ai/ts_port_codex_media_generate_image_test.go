package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const (
	codexImagePrompt = "sunny day at the beach"
	codexImagePNG    = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVR4nGMAAQAABQABDQottAAAAABJRU5ErkJggg=="
	codexImageJPEG   = "/9j/4AAQSkZJRgABAQEAYABgAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/2wBDAQkJCQwLDBgNDRgyIRwhMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjL/wAARCAABAAEDASIAAhEBAxEB/8QAFQABAQAAAAAAAAAAAAAAAAAAAAb/xAAUEAEAAAAAAAAAAAAAAAAAAAAA/8QAFQEBAQAAAAAAAAAAAAAAAAAAAAX/xAAUEQEAAAAAAAAAAAAAAAAAAAAA/9oADAMBAAIRAxEAPwCdABmX/9k="
	codexImageGIF    = "R0lGODlhAQABAIAAAAUEBAAAACwAAAAAAQABAAACAkQBADs="
)

func codexImageBytes(t *testing.T, encoded string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func codexImageResponse(images ...string) *types.ImageResult {
	return &types.ImageResult{
		Base64Images: images, Warnings: []types.Warning{},
		Response:         &types.ResponseMetadata{Timestamp: time.Now(), ModelID: "test-model-id", Headers: map[string]string{}},
		ProviderMetadata: map[string]interface{}{"testProvider": map[string]interface{}{"images": make([]interface{}, len(images))}},
	}
}

func codexImageModel(raw *types.ImageResult) *testutil.MockImageModel {
	return &testutil.MockImageModel{
		ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoGenerateFunc: func(context.Context, *provider.ImageGenerateOptions) (*types.ImageResult, error) {
			return raw, nil
		},
	}
}

// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > should send args to doGenerate
func TestTSPortCodexMediaImageArgs(t *testing.T) {
	type contextKey struct{}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), contextKey{}, "signal"))
	defer cancel()
	file := provider.ImageFile{Type: "file", Data: codexImageBytes(t, codexImagePNG)}
	options := map[string]interface{}{"mock-provider": map[string]interface{}{"style": "vivid"}}
	var got *provider.ImageGenerateOptions
	var gotContext context.Context
	model := codexImageModel(nil)
	model.DoGenerateFunc = func(ctx context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
		got, gotContext = opts, ctx
		return codexImageResponse(codexImagePNG), nil
	}
	_, err := GenerateImage(ctx, GenerateImageOptions{
		Model: model, Prompt: codexImagePrompt, Files: []provider.ImageFile{file}, Mask: &file,
		Size: "1024x1024", AspectRatio: "16:9", Seed: intPtrT(12345), ProviderOptions: options,
		Headers: map[string]string{"custom-request-header": "request-header-value"},
	})
	wantFile := provider.ImageFile{Type: "file", Data: codexImageBytes(t, codexImagePNG), MediaType: "image/png"}
	want := &provider.ImageGenerateOptions{
		Prompt: codexImagePrompt, N: intPtrT(1), Files: []provider.ImageFile{wantFile}, Mask: &wantFile,
		Size: "1024x1024", AspectRatio: "16:9", Seed: intPtrT(12345), ProviderOptions: options,
		Headers: map[string]string{"custom-request-header": "request-header-value", "user-agent": "ai/" + sdkversion.Version},
	}
	if err != nil || !reflect.DeepEqual(got, want) || gotContext == nil || gotContext.Done() == nil || gotContext.Value(contextKey{}) != "signal" {
		t.Fatalf("call options = %#v, want %#v, context = %v, error = %v", got, want, gotContext, err)
	}
}

// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > should return warnings
func TestTSPortCodexMediaImageWarnings(t *testing.T) {
	raw := codexImageResponse(codexImagePNG)
	raw.Warnings = []types.Warning{{Type: "other", Message: "Setting is not supported"}}
	got, err := GenerateImage(t.Context(), GenerateImageOptions{Model: codexImageModel(raw), Prompt: codexImagePrompt})
	if err != nil || !reflect.DeepEqual(got.Warnings, raw.Warnings) {
		t.Fatalf("result = %#v, want warnings %#v, error = %v", got, raw.Warnings, err)
	}
}

// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > should call logWarnings with the correct warnings
func TestTSPortCodexMediaImageLogWarnings(t *testing.T) {
	t.Setenv("AI_SDK_LOG_WARNINGS", "")
	calls := core23LogWarnings(t)
	raw := codexImageResponse(codexImagePNG)
	raw.Warnings = []types.Warning{
		{Type: "other", Message: "Setting is not supported"},
		{Type: "unsupported", Feature: "size", Details: "Size parameter not supported"},
	}
	if _, err := GenerateImage(t.Context(), GenerateImageOptions{Model: codexImageModel(raw), Prompt: codexImagePrompt}); err != nil {
		t.Fatal(err)
	}
	want := []LogWarningsOptions{{Warnings: raw.Warnings, Provider: "mock-provider", Model: "mock-model-id"}}
	if got := calls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warning log calls = %#v, want %#v", got, want)
	}
}

func TestTSPortCodexMediaImageData(t *testing.T) {
	png, jpeg := codexImageBytes(t, codexImagePNG), codexImageBytes(t, codexImageJPEG)
	for _, tc := range []struct {
		name                                  string
		inputBytes, firstOnly, checkMediaType bool
	}{
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > base64 image data > should return generated images with correct mime types
		{"Base64", false, false, true},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > base64 image data > should return the first image with correct mime type
		{"First", false, true, true},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > uint8array image data > should return generated images
		{"Uint8Array", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := codexImageResponse(codexImagePNG, codexImageJPEG)
			if tc.inputBytes {
				raw.Base64Images = nil
				raw.Images = [][]byte{png, jpeg}
			}
			result, err := GenerateImage(t.Context(), GenerateImageOptions{Model: codexImageModel(raw), Prompt: codexImagePrompt})
			if err != nil {
				t.Fatal(err)
			}
			wantBytes := [][]byte{png, jpeg}
			wantBase64 := []string{codexImagePNG, codexImageJPEG}
			wantMediaType := []string{"image/png", "image/jpeg"}
			got := result.Images
			if tc.firstOnly {
				got, wantBytes = []types.GeneratedFile{result.Image}, wantBytes[:1]
			}
			if len(got) != len(wantBytes) {
				t.Fatalf("images = %d, want %d", len(got), len(wantBytes))
			}
			for i, image := range got {
				if !reflect.DeepEqual(image.Uint8Array(), wantBytes[i]) || image.Base64() != wantBase64[i] ||
					(tc.checkMediaType && image.MediaType != wantMediaType[i]) {
					t.Fatalf("image %d = %#v, want original bytes, Base64 and media type %s", i, image, wantMediaType[i])
				}
			}
		})
	}
}

type codexImageLimitModel struct {
	*testutil.MockImageModel
	limit func() int
}

func (m codexImageLimitModel) MaxImagesPerCall() int { return m.limit() }

func TestTSPortCodexMediaImageBatches(t *testing.T) {
	for _, tc := range []struct {
		name          string
		checkWarnings bool
		method        bool
	}{
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > when several calls are required > should generate images
		{"Images", false, false},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > when several calls are required > should aggregate warnings
		{"Warnings", true, false},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > when several calls are required > should generate with maxImagesPerCall = %s
		{"LimitMethod", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := codexImageModel(nil)
			model.MaxImages = 2
			options := map[string]interface{}{"mock-provider": map[string]interface{}{"style": "vivid"}}
			var calls []*provider.ImageGenerateOptions
			var mu sync.Mutex
			batches := map[int][]string{2: {codexImagePNG, codexImageJPEG}, 1: {codexImageGIF}}
			model.DoGenerateFunc = func(_ context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
				mu.Lock()
				calls = append(calls, opts)
				mu.Unlock()
				if opts.N == nil || batches[*opts.N] == nil {
					return nil, fmt.Errorf("unexpected image batch: %#v", opts)
				}
				raw := codexImageResponse(batches[*opts.N]...)
				if tc.checkWarnings {
					raw.Warnings = []types.Warning{{Type: "other", Message: strconv.Itoa(3 - *opts.N)}}
				}
				return raw, nil
			}
			var imageModel provider.ImageModel = model
			limitCalls := 0
			if tc.method {
				imageModel = codexImageLimitModel{MockImageModel: model, limit: func() int {
					limitCalls++
					return 2
				}}
			}
			result, err := GenerateImage(t.Context(), GenerateImageOptions{
				Model: imageModel, Prompt: codexImagePrompt, N: intPtrT(3), Size: "1024x1024",
				AspectRatio: "16:9", Seed: intPtrT(12345), ProviderOptions: options,
				Headers: map[string]string{"custom-request-header": "request-header-value"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(calls) != 2 || *calls[0].N+*calls[1].N != 3 {
				t.Fatalf("expected provider calls with N=2 and N=1, got %#v", calls)
			}
			for _, got := range calls {
				want := &provider.ImageGenerateOptions{
					Prompt: codexImagePrompt, N: intPtrT(*got.N), Size: "1024x1024",
					AspectRatio: "16:9", Seed: intPtrT(12345), ProviderOptions: options,
					Headers: map[string]string{"custom-request-header": "request-header-value", "user-agent": "ai/" + sdkversion.Version},
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("call options = %#v, want %#v", got, want)
				}
			}
			if tc.method && limitCalls != 1 {
				t.Fatalf("limit method calls = %d, want 1", limitCalls)
			}
			if tc.checkWarnings {
				want := []types.Warning{{Type: "other", Message: "1"}, {Type: "other", Message: "2"}}
				if !reflect.DeepEqual(result.Warnings, want) {
					t.Fatalf("warnings = %#v, want %#v", result.Warnings, want)
				}
			} else {
				var got []string
				for _, img := range result.Images {
					got = append(got, img.Base64())
				}
				want := []string{codexImagePNG, codexImageJPEG, codexImageGIF}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("images = %q, want %q", got, want)
				}
			}
		})
	}
}

// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > error handling > should retry when no images are returned and a later attempt succeeds
func TestTSPortCodexMediaImageRetrySuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := codexImageResponse()
		first.Response.Timestamp = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		first.Response.ModelID = "empty-attempt-model"
		first.ProviderMetadata = map[string]interface{}{"testProvider": map[string]interface{}{"images": []interface{}{}, "attempt": "empty"}}
		first.Usage = types.ImageUsage{InputTokens: 10, TotalTokens: 10}
		second := codexImageResponse(codexImagePNG)
		second.Response.Timestamp = first.Response.Timestamp.AddDate(0, 0, 1)
		second.Response.ModelID = "successful-attempt-model"
		second.ProviderMetadata = map[string]interface{}{"testProvider": map[string]interface{}{"images": []interface{}{map[string]interface{}{"attempt": "success"}}, "attempt": "success"}}
		second.Usage = types.ImageUsage{InputTokens: 20, OutputTokens: 1, TotalTokens: 21}
		attempts := 0
		model := codexImageModel(nil)
		model.DoGenerateFunc = func(context.Context, *provider.ImageGenerateOptions) (*types.ImageResult, error) {
			attempts++
			switch attempts {
			case 1:
				return first, nil
			case 2:
				return second, nil
			default:
				return nil, errors.New("unexpected image retry")
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		result, err := GenerateImage(ctx, GenerateImageOptions{Model: model, Prompt: codexImagePrompt, MaxRetries: intPtrT(2)})
		if err != nil {
			t.Fatal(err)
		}
		if attempts != 2 || len(result.Images) != 1 || len(result.Calls) != 2 {
			t.Fatalf("attempts = %d, images = %d, calls = %d, want 2, 1, 2", attempts, len(result.Images), len(result.Calls))
		}
		for i, raw := range []*types.ImageResult{first, second} {
			got := result.Calls[i]
			if len(got.Images) != i || !reflect.DeepEqual(got.ProviderMetadata, raw.ProviderMetadata) ||
				!reflect.DeepEqual(got.Response, raw.Response) || got.Usage != raw.Usage {
				t.Fatalf("call %d = %#v, want %d images, provider metadata, response and usage from %#v", i, got, i, raw)
			}
		}
		if !reflect.DeepEqual(result.Responses, []*types.ResponseMetadata{first.Response, second.Response}) ||
			result.Usage != (types.ImageUsage{InputTokens: 30, OutputTokens: 1, TotalTokens: 31}) {
			t.Fatalf("responses = %#v and usage = %#v, want both attempts and 30/1/31", result.Responses, result.Usage)
		}
	})
}

func TestTSPortCodexMediaImageEmpty(t *testing.T) {
	date := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                 string
		retries              *int
		terminal, checkCalls bool
		attempts             int
		headers              map[string]string
	}{
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > error handling > should not retry provider-classified terminal empty results
		{"Terminal", intPtrT(2), true, false, 1, map[string]string{}},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > error handling > should throw NoImageGeneratedError after no-image retries are exhausted
		{"Exhausted", intPtrT(1), false, false, 2, map[string]string{}},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > error handling > should throw NoImageGeneratedError when no images are returned
		{"NoImages", new(int), false, false, 1, map[string]string{}},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > error handling > should preserve per-call diagnostics when no images are returned
		{"Diagnostics", nil, true, true, 1, map[string]string{"x-request-id": "request-id"}},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > error handling > should include response headers in error when no images generated
		{"ResponseHeaders", new(int), false, false, 1, map[string]string{"custom-response-header": "response-header-value", "user-agent": "ai/0.0.0-test"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var raws []*types.ImageResult
				model := codexImageModel(nil)
				model.DoGenerateFunc = func(context.Context, *provider.ImageGenerateOptions) (*types.ImageResult, error) {
					raw := codexImageResponse()
					raw.Response.Timestamp = date.AddDate(0, 0, len(raws))
					raw.Response.Headers = tc.headers
					if tc.terminal {
						raw.IsRetryable = new(bool)
						raw.ProviderMetadata = map[string]interface{}{"testProvider": map[string]interface{}{"images": []interface{}{}, "reason": "content-filter"}}
					}
					if tc.checkCalls {
						raw.ProviderMetadata = map[string]interface{}{"google": map[string]interface{}{"images": []interface{}{}, "promptFeedback": map[string]interface{}{"blockReason": "SAFETY"}}}
						raw.Usage = types.ImageUsage{InputTokens: 7, TotalTokens: 7}
						raw.Warnings = []types.Warning{{Type: "other", Message: "prompt was blocked"}}
					}
					raws = append(raws, raw)
					return raw, nil
				}
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				_, err := GenerateImage(ctx, GenerateImageOptions{Model: model, Prompt: codexImagePrompt, MaxRetries: tc.retries})
				var noImages *NoImageGeneratedError
				if !errors.As(err, &noImages) || err.Error() != "No image generated." {
					t.Fatalf("error = %T %v, want NoImageGeneratedError", err, err)
				}
				if len(raws) != tc.attempts || len(noImages.Responses) != tc.attempts {
					t.Fatalf("attempts = %d and responses = %d, want %d", len(raws), len(noImages.Responses), tc.attempts)
				}
				for i, raw := range raws {
					if !reflect.DeepEqual(noImages.Responses[i], raw.Response) {
						t.Fatalf("response %d = %#v, want %#v", i, noImages.Responses[i], raw.Response)
					}
				}
				if tc.checkCalls {
					raw := raws[0]
					want := []GenerateImageCall{{
						Images: []types.GeneratedFile{}, ProviderMetadata: raw.ProviderMetadata, Response: raw.Response,
						Warnings: raw.Warnings, Usage: raw.Usage,
					}}
					if !reflect.DeepEqual(noImages.Calls, want) {
						t.Fatalf("call diagnostics = %#v, want %#v", noImages.Calls, want)
					}
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > should return response metadata
func TestTSPortCodexMediaImageResponseMetadata(t *testing.T) {
	raw := codexImageResponse(codexImagePNG)
	date := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	raw.Response = &types.ResponseMetadata{Timestamp: date, ModelID: "test-model", Headers: map[string]string{"x-test": "value"}}
	result, err := GenerateImage(t.Context(), GenerateImageOptions{Model: codexImageModel(raw), Prompt: codexImagePrompt})
	if err != nil {
		t.Fatal(err)
	}
	want := []*types.ResponseMetadata{{Timestamp: date, ModelID: "test-model", Headers: map[string]string{"x-test": "value"}}}
	if !reflect.DeepEqual(result.Responses, want) {
		t.Fatalf("responses = %#v, want %#v", result.Responses, want)
	}
}

// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > should expose empty usage when provider does not report usage
func TestTSPortCodexMediaImageEmptyUsage(t *testing.T) {
	result, err := GenerateImage(t.Context(), GenerateImageOptions{Model: codexImageModel(codexImageResponse(codexImagePNG)), Prompt: codexImagePrompt})
	if err != nil {
		t.Fatal(err)
	}
	if result.Usage != (types.ImageUsage{}) {
		t.Fatalf("usage = %#v, want unset usage represented by zero-value Go fields", result.Usage)
	}
	wire, err := json.Marshal(result.Usage)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]interface{}
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"inputTokens", "outputTokens", "totalTokens"} {
		if _, present := fields[key]; present {
			t.Fatalf("usage = %s, want %s omitted", wire, key)
		}
	}
}

func TestTSPortCodexMediaImageDataURLs(t *testing.T) {
	png := provider.ImageFile{Type: "file", Data: codexImageBytes(t, codexImagePNG), MediaType: "image/png"}
	jpeg := provider.ImageFile{Type: "file", Data: codexImageBytes(t, codexImageJPEG), MediaType: "image/jpeg"}
	pngURL := provider.ImageFile{Type: "url", URL: "data:image/png;base64," + codexImagePNG}
	jpegURL := provider.ImageFile{Type: "url", URL: "data:image/jpeg;base64," + codexImageJPEG}
	inferred := provider.ImageFile{Type: "url", URL: "data:;base64," + codexImagePNG}
	pngBytes, jpegBytes := provider.ImageFile{Type: "file", Data: png.Data}, provider.ImageFile{Type: "file", Data: jpeg.Data}
	for _, tc := range []struct {
		name             string
		files, wantFiles []provider.ImageFile
		mask, wantMask   *provider.ImageFile
	}{
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: data URL handling > should handle data URL with media type in prompt images
		{"PNG", []provider.ImageFile{pngURL}, []provider.ImageFile{png}, nil, nil},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: data URL handling > should handle data URL with jpeg media type
		{"JPEG", []provider.ImageFile{jpegURL}, []provider.ImageFile{jpeg}, nil, nil},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: data URL handling > should handle data URL as mask
		{"Mask", []provider.ImageFile{pngBytes}, []provider.ImageFile{png}, &pngURL, &png},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: data URL handling > should detect media type from data when data URL has no media type
		{"Inferred", []provider.ImageFile{inferred}, []provider.ImageFile{png}, nil, nil},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: data URL handling > should handle multiple data URLs in prompt images
		{"Multiple", []provider.ImageFile{pngURL, jpegURL}, []provider.ImageFile{png, jpeg}, nil, nil},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: data URL handling > should handle mix of data URLs and base64 strings
		{"Mixed", []provider.ImageFile{pngURL, jpegBytes}, []provider.ImageFile{png, jpeg}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got *provider.ImageGenerateOptions
			model := codexImageModel(nil)
			model.DoGenerateFunc = func(_ context.Context, opts *provider.ImageGenerateOptions) (*types.ImageResult, error) {
				got = opts
				return codexImageResponse(codexImagePNG), nil
			}
			_, err := GenerateImage(t.Context(), GenerateImageOptions{Model: model, Prompt: codexImagePrompt, Files: tc.files, Mask: tc.mask})
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || !reflect.DeepEqual(got.Files, tc.wantFiles) || !reflect.DeepEqual(got.Mask, tc.wantMask) {
				t.Fatalf("call options = %#v, want files %#v and mask %#v", got, tc.wantFiles, tc.wantMask)
			}
		})
	}
}
