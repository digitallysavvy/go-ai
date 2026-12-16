package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of packages/google/src/google-image-model.test.ts cases that need no
// image response. Requests go to a recording RoundTripper (providerCapture).

// TS: packages/google/src/google-image-model.test.ts :: GoogleImageModel > capabilities > advertises file=$supportsFileInputs and mask=$supportsMaskInputs for $modelId
func TestTSPortGoogleImageCapabilities(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		modelID    string
		file, mask *bool
	}{
		{"gemini-2.5-flash-image", &yes, &no}, {"gemini-3-pro-image-preview", &yes, &no},
		{"gemini-3.1-flash-image-preview", &yes, &no}, {"gemini-nano-banana-2.1", &yes, &no},
		{"gemini-2.5-pro", nil, nil}, {"gemini-3-pro-preview", nil, nil}, {"gemini-custom", nil, nil}, {"legacy-image-model", nil, nil},
	} {
		t.Run(tc.modelID, func(t *testing.T) {
			m := NewImageModel(New(Config{APIKey: "k"}), tc.modelID)
			if !boolPtrEqual(m.SupportsFileInputs(), tc.file) || !boolPtrEqual(m.SupportsMaskInputs(), tc.mask) {
				t.Fatalf("file=%v mask=%v, want %v %v", m.SupportsFileInputs(), m.SupportsMaskInputs(), tc.file, tc.mask)
			}
		})
	}
}

// TS: packages/google/src/google-image-model.test.ts :: GoogleImageModel > maxImagesPerCall > should default to a supported per-call limit
func TestTSPortGoogleImageDefaultMaxImagesPerCall(t *testing.T) {
	if got := NewImageModel(New(Config{APIKey: "k"}), "gemini-2.5-flash-image").MaxImagesPerCall(); got != 1 {
		t.Fatalf("MaxImagesPerCall = %d", got)
	}
}

// TS: packages/google/src/google-image-model.test.ts :: GoogleImageModel > maxImagesPerCall > should respect a custom setting
func TestTSPortGoogleImageCustomMaxImagesPerCall(t *testing.T) {
	five := 5
	m := NewImageModelWithSettings(New(Config{APIKey: "k"}), "gemini-2.5-flash-image", &ImageModelSettings{MaxImagesPerCall: &five})
	if got := m.MaxImagesPerCall(); got != 5 {
		t.Fatalf("MaxImagesPerCall = %d, want 5", got)
	}
	// nil settings and an unset field keep the default of 1.
	if got := NewImageModelWithSettings(New(Config{APIKey: "k"}), "gemini-2.5-flash-image", nil).MaxImagesPerCall(); got != 1 {
		t.Fatalf("nil settings: MaxImagesPerCall = %d, want 1", got)
	}
	if got := NewImageModelWithSettings(New(Config{APIKey: "k"}), "gemini-2.5-flash-image", &ImageModelSettings{}).MaxImagesPerCall(); got != 1 {
		t.Fatalf("unset field: MaxImagesPerCall = %d, want 1", got)
	}
}

// TS: packages/google/src/google-image-model.test.ts :: GoogleImageModel > doGenerate > should reject non-Gemini model IDs before sending a request
func TestTSPortGoogleImageRejectsNonGeminiModels(t *testing.T) {
	p, c := capturedGoogle(Config{BaseURL: "https://api.example.com/v1beta"})
	m, _ := p.ImageModel("legacy-image-model")
	_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "A beautiful sunset", ProviderOptions: map[string]interface{}{}})
	want := "Google image models other than Gemini are no longer supported. Use a model ID that starts with `gemini-`."
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v", err)
	}
	if len(c.reqs) != 0 {
		t.Fatalf("%d requests sent", len(c.reqs))
	}
}

// TS sends data 'base64-source-image' (a string passed through as is). Go
// ImageFile.Data is raw bytes that are base64-encoded on the wire, so the TS
// literal cannot be expressed; the bytes of "source-image" are used and the
// literal-passthrough assertion is not made.
// TS: packages/google/src/google-image-model.test.ts :: GoogleImageModel > doGenerate > should include input images for editing
func TestTSPortGoogleImageIncludesInputImages(t *testing.T) {
	p, c := capturedGoogle(Config{BaseURL: "https://api.example.com/v1beta"})
	m, _ := p.ImageModel("gemini-2.5-flash-image")
	_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Add a hat to this cat", ProviderOptions: map[string]interface{}{},
		Files: []provider.ImageFile{{Type: "file", Data: []byte("source-image"), MediaType: "image/png"}},
	})
	c.first(t)
	var got struct {
		Contents []map[string]interface{} `json:"contents"`
	}
	if err := json.Unmarshal(c.bodies[0], &got); err != nil {
		t.Fatal(err)
	}
	want := []interface{}{map[string]interface{}{"role": "user", "parts": []interface{}{
		map[string]interface{}{"text": "Add a hat to this cat"},
		map[string]interface{}{"inlineData": map[string]interface{}{"mimeType": "image/png", "data": base64.StdEncoding.EncodeToString([]byte("source-image"))}},
	}}}
	if !jsonEq(got.Contents, want) {
		t.Fatalf("contents = %v", got.Contents)
	}
}

// TS: packages/google/src/google-image-model.test.ts :: GoogleImageModel > doGenerate > should reject unsupported URL editing input and masks
func TestTSPortGoogleImageRejectsURLEditingInputAndMasks(t *testing.T) {
	p, _ := capturedGoogle(Config{BaseURL: "https://api.example.com/v1beta"})
	m, _ := p.ImageModel("gemini-2.5-flash-image")
	_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Add a hat to this cat", ProviderOptions: map[string]interface{}{},
		Files: []provider.ImageFile{{Type: "url", URL: "https://example.com/cat.png"}},
	})
	if err == nil || !regexp.MustCompile(`media type "image/\*".*not passed as inline bytes`).MatchString(err.Error()) {
		t.Fatalf("url error = %v", err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Edit this image", ProviderOptions: map[string]interface{}{},
		Mask: &provider.ImageFile{Type: "file", Data: []byte("mask-image"), MediaType: "image/png"},
	})
	if err == nil || !strings.Contains(err.Error(), "Gemini image models do not support mask-based image editing.") {
		t.Fatalf("mask error = %v", err)
	}
}
