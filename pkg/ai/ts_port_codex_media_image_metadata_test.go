package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > should return provider metadata
func TestTSPortCodexMediaImageProviderMetadata(t *testing.T) {
	raw := codexImageResponse(codexImagePNG, codexImagePNG)
	raw.Response.Timestamp = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	raw.Response.ModelID = "test-model"
	revised := map[string]interface{}{"revisedPrompt": "test-revised-prompt"}
	raw.ProviderMetadata = map[string]interface{}{"testProvider": map[string]interface{}{"images": []interface{}{revised, nil}}}
	result, err := GenerateImage(t.Context(), GenerateImageOptions{Model: codexImageModel(raw), Prompt: codexImagePrompt})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.ProviderMetadata, raw.ProviderMetadata) || len(result.Images) != 2 ||
		!reflect.DeepEqual(result.Images[0].ProviderMetadata, map[string]interface{}{"testProvider": revised}) ||
		result.Images[1].ProviderMetadata != nil {
		t.Fatalf("provider metadata = %#v and images = %#v, want aggregate with a null entry and per-image metadata for the first image only", result.ProviderMetadata, result.Images)
	}
}

// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > preserves metadata for provider %s across calls and images
func TestTSPortCodexMediaImageProviderNames(t *testing.T) {
	for _, name := range []string{"__proto__", "constructor", "toString"} {
		t.Run(name, func(t *testing.T) {
			model := codexImageModel(nil)
			model.MaxImages = 1
			model.DoGenerateFunc = func(context.Context, *provider.ImageGenerateOptions) (*types.ImageResult, error) {
				raw := codexImageResponse(codexImagePNG)
				raw.ProviderMetadata = map[string]interface{}{name: map[string]interface{}{"images": []interface{}{map[string]interface{}{"seed": 42}}}}
				return raw, nil
			}
			result, err := GenerateImage(t.Context(), GenerateImageOptions{Model: model, Prompt: codexImagePrompt, N: intPtrT(2)})
			if err != nil {
				t.Fatal(err)
			}
			entry := map[string]interface{}{"seed": 42}
			want := map[string]interface{}{name: map[string]interface{}{"images": []interface{}{entry, entry}}}
			if len(result.Images) != 2 || !reflect.DeepEqual(result.ProviderMetadata, want) {
				t.Fatalf("images = %d and provider metadata = %#v, want two images and %#v", len(result.Images), result.ProviderMetadata, want)
			}
			for _, img := range result.Images {
				if want := map[string]interface{}{name: entry}; !reflect.DeepEqual(img.ProviderMetadata, want) {
					t.Fatalf("per-image provider metadata = %#v, want %#v", img.ProviderMetadata, want)
				}
			}
		})
	}
}

func TestTSPortCodexMediaImageMetadataMerging(t *testing.T) {
	for _, tc := range []struct {
		name                string
		n, max              int
		provider            string
		first, second, want string
	}{
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should drop empty images array for gateway provider
		{"DropEmptyGateway", 1, 1, "gateway",
			`{"gateway":{"images":[],"routing":{"provider":"vertex"},"cost":"0.04"}}`, "",
			`{"routing":{"provider":"vertex"},"cost":"0.04"}`},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should not drop empty images array for non-gateway providers
		{"KeepEmptyOpenAI", 1, 1, "openai",
			`{"openai":{"images":[],"usage":{"tokens":100}}}`, "",
			`{"images":[]}`},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should handle provider metadata without images field
		{"WithoutImages", 1, 1, "gateway",
			`{"gateway":{"routing":{"provider":"vertex"},"cost":"0.04"}}`, "",
			`{"routing":{"provider":"vertex"},"cost":"0.04"}`},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should handle undefined providerMetadata
		{"Undefined", 1, 1, "", "", "", `{}`},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should merge multiple providers from same call
		{"MultipleProviders", 2, 2, "",
			`{"vertex":{"images":[{"revisedPrompt":"revised-1"},{"revisedPrompt":"revised-2"}]},"gateway":{"images":[],"routing":{"provider":"vertex"},"cost":"0.08"}}`, "",
			`{"vertex":{"images":[{"revisedPrompt":"revised-1"},{"revisedPrompt":"revised-2"}]},"gateway":{"routing":{"provider":"vertex"},"cost":"0.08"}}`},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should preserve null values in images array
		{"Null", 2, 2, "openai",
			`{"openai":{"images":[{"revisedPrompt":"revised"},null]}}`, "",
			`{"images":[{"revisedPrompt":"revised"},null]}`},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should handle complex nested metadata structures
		{"Nested", 1, 1, "gateway",
			`{"gateway":{"images":[],"routing":{"provider":"vertex","attempts":[{"provider":"openai","success":false},{"provider":"vertex","success":true}]},"cost":"0.04","marketCost":"0.06","generationId":"gen-abc-123"}}`, "",
			`{"routing":{"provider":"vertex","attempts":[{"provider":"openai","success":false},{"provider":"vertex","success":true}]},"cost":"0.04","marketCost":"0.06","generationId":"gen-abc-123"}`},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should handle empty gateway images across multiple calls
		{"DropEmptyAcrossCalls", 2, 1, "gateway",
			`{"gateway":{"images":[],"routing":{"provider":"vertex"}}}`,
			`{"gateway":{"images":[],"cost":"0.04"}}`,
			`{"routing":{"provider":"vertex"},"cost":"0.04"}`},
		// TS: packages/ai/src/generate-image/generate-image.test.ts :: generateImage > provider metadata merging > should keep images array for gateway if non-empty
		{"KeepNonEmptyGateway", 1, 1, "gateway",
			`{"gateway":{"images":[{"metadata":"value"}],"routing":{"provider":"vertex"},"cost":"0.04"}}`, "",
			`{"images":[{"metadata":"value"}],"routing":{"provider":"vertex"},"cost":"0.04"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := codexImageResponse(codexImagePNG)
			second := codexImageResponse(codexImageJPEG)
			if tc.max == 2 {
				first.Base64Images = append(first.Base64Images, codexImageJPEG)
			}
			for _, input := range []struct {
				data string
				raw  *types.ImageResult
			}{{tc.first, first}, {tc.second, second}} {
				input.raw.ProviderMetadata = nil
				if input.data != "" {
					if err := json.Unmarshal([]byte(input.data), &input.raw.ProviderMetadata); err != nil {
						t.Fatal(err)
					}
				}
			}
			var calls atomic.Int32
			model := codexImageModel(nil)
			model.MaxImages = tc.max
			model.DoGenerateFunc = func(context.Context, *provider.ImageGenerateOptions) (*types.ImageResult, error) {
				if calls.Add(1) == 1 {
					return first, nil
				}
				return second, nil
			}
			result, err := GenerateImage(t.Context(), GenerateImageOptions{Model: model, Prompt: codexImagePrompt, N: &tc.n})
			if err != nil {
				t.Fatal(err)
			}
			var want map[string]interface{}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			var got interface{} = result.ProviderMetadata
			if tc.provider != "" {
				got = result.ProviderMetadata[tc.provider]
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("provider metadata = %#v, want %#v", got, want)
			}
		})
	}
}
