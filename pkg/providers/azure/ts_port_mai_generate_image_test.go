package azure

import (
	"context"
	stdhttp "net/http"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Ports of packages/azure/src/azure-mai-image-generate-image.test.ts through
// the core GenerateImage (the TS tests call generateImage). Helpers:
// newMaiServer, maiImageModel in azure_mai_image_test.go.

const tsportMaiGenerateResponse = `{"size":"1024x1024","usage":{"num_output_tokens":1024,"num_input_text_tokens":5,"num_input_image_tokens":0},"data":[{"b64_json":"iVBORw0KGgo="}]}`

// TS: packages/azure/src/azure-mai-image-generate-image.test.ts :: Azure MAI-Image generateImage integration > returns n images for MAI-Image deployments
func TestTSPortMaiGenerateImageReturnsNImages(t *testing.T) {
	server, c := newMaiServer(t, func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(tsportMaiGenerateResponse))
	})
	n := 2
	result, err := ai.GenerateImage(context.Background(), ai.GenerateImageOptions{Model: maiImageModel(t, server, "MAI-Image-2.6"), Prompt: "A red apple", N: &n})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Images) != 2 || len(c.paths) != 2 {
		t.Fatalf("images = %d, requests = %d", len(result.Images), len(c.paths))
	}
}

// TS: packages/azure/src/azure-mai-image-generate-image.test.ts :: Azure MAI-Image generateImage integration > returns n images when api: mai overrides an OpenAI-looking deployment
func TestTSPortMaiGenerateImageApiMaiOverridesOpenAILookingDeployment(t *testing.T) {
	server, c := newMaiServer(t, func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(tsportMaiGenerateResponse))
	})
	n := 2
	result, err := ai.GenerateImage(context.Background(), ai.GenerateImageOptions{
		Model: maiImageModel(t, server, "gpt-image-production"), Prompt: "A red apple", N: &n,
		ProviderOptions: map[string]interface{}{"azure": map[string]interface{}{"api": "mai"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Images) != 2 || len(c.paths) != 2 {
		t.Fatalf("images = %d, requests = %d", len(result.Images), len(c.paths))
	}
	for _, p := range c.paths {
		if p != "/mai/v1/images/generations" {
			t.Errorf("path = %q", p)
		}
	}
	if result.Usage.InputTokens != 10 || result.Usage.OutputTokens != 2048 {
		t.Errorf("usage = %#v, want input 10, output 2048", result.Usage)
	}
}

// TS: packages/azure/src/azure-mai-image-generate-image.test.ts :: Azure MAI-Image generateImage integration > sends a transparent background for MAI-Image-2.7 models
func TestTSPortMaiGenerateImageTransparentBackground(t *testing.T) {
	server, c := newMaiServer(t, func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(tsportMaiGenerateResponse))
	})
	result, err := ai.GenerateImage(context.Background(), ai.GenerateImageOptions{
		Model: maiImageModel(t, server, "MAI-Image-2.7-Flash"), Prompt: "A red apple",
		ProviderOptions: map[string]interface{}{"azure": map[string]interface{}{"background": "transparent"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.paths) != 1 || c.paths[0] != "/mai/v1/images/generations" {
		t.Fatalf("paths = %v", c.paths)
	}
	want := map[string]interface{}{"model": "MAI-Image-2.7-Flash", "prompt": "A red apple", "background": "transparent"}
	if !reflect.DeepEqual(c.jsonBody, want) {
		t.Fatalf("body = %v, want %v", c.jsonBody, want)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %v", result.Warnings)
	}
}
