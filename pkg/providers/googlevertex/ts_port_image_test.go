package googlevertex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func tsiModel(t *testing.T, modelID string) (*ImageModel, *tsvbTransport) {
	t.Helper()
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "us-central1", BaseURL: "https://api.example.com", Headers: map[string]string{"api-key": "test-key"}})
	m, err := p.ImageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	return m.(*ImageModel), tr
}

// TS: packages/google-vertex/src/google-vertex-image-model.test.ts :: GoogleVertexImageModel > capabilities > advertises file=$supportsFileInputs and mask=$supportsMaskInputs for $modelId
//
// TS undefined is a nil *bool in Go.
func TestTSPortImageCapabilities(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		modelID    string
		file, mask *bool
	}{
		{"gemini-2.5-flash-image", &yes, &no}, {"gemini-3-pro-image-preview", &yes, &no},
		{"gemini-3.1-flash-image-preview", &yes, &no}, {"gemini-nano-banana-2.1", &yes, &no},
		{"gemini-2.5-pro", nil, nil}, {"gemini-3-pro-preview", nil, nil}, {"gemini-custom", nil, nil}, {"legacy-image-model", nil, nil},
	} {
		t.Run(c.modelID, func(t *testing.T) {
			m, _ := tsiModel(t, c.modelID)
			if !reflect.DeepEqual(m.SupportsFileInputs(), c.file) || !reflect.DeepEqual(m.SupportsMaskInputs(), c.mask) {
				t.Fatalf("file = %v, mask = %v", m.SupportsFileInputs(), m.SupportsMaskInputs())
			}
		})
	}
}

// TS: packages/google-vertex/src/google-vertex-image-model.test.ts :: GoogleVertexImageModel > should return 1 for maxImagesPerCall
func TestTSPortImageMaxImagesPerCall(t *testing.T) {
	m, _ := tsiModel(t, "gemini-2.5-flash-image")
	if got := m.MaxImagesPerCall(); got != 1 {
		t.Fatalf("MaxImagesPerCall() = %d", got)
	}
}

// TS: packages/google-vertex/src/google-vertex-image-model.test.ts :: GoogleVertexImageModel > doGenerate > should reject non-Gemini model IDs before sending a request
func TestTSPortImageRejectsNonGeminiModelBeforeRequest(t *testing.T) {
	m, tr := tsiModel(t, "legacy-image-model")
	_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "A beautiful sunset"})
	want := "Google image models other than Gemini are no longer supported. Use a model ID that starts with `gemini-`."
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("requests = %d, want 0", len(tr.reqs))
	}
}

// TS: packages/google-vertex/src/google-vertex-image-model.test.ts :: GoogleVertexImageModel > doGenerate > should include input images for editing
//
// TS passes the already-base64 string 'base64-source-image' as the file data;
// Go ImageFile.Data is raw bytes that the provider base64-encodes, so the raw
// bytes "source-image" are given and the expected inlineData.data is their
// base64. The whole contents array is compared as in TS (toStrictEqual).
func TestTSPortImageIncludesInputImagesForEditing(t *testing.T) {
	m, tr := tsiModel(t, "gemini-2.5-flash-image")
	_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Add a hat to this cat",
		Files:  []provider.ImageFile{{Type: "file", Data: []byte("source-image"), MediaType: "image/png"}},
	})
	tr.url(t)
	var body struct {
		Contents []interface{} `json:"contents"`
	}
	if err := json.Unmarshal(tr.bodies[0], &body); err != nil {
		t.Fatal(err)
	}
	want := []interface{}{map[string]interface{}{
		"role": "user",
		"parts": []interface{}{
			map[string]interface{}{"text": "Add a hat to this cat"},
			map[string]interface{}{"inlineData": map[string]interface{}{"mimeType": "image/png", "data": base64.StdEncoding.EncodeToString([]byte("source-image"))}},
		},
	}}
	if !reflect.DeepEqual(body.Contents, want) {
		t.Fatalf("contents = %v, want %v", body.Contents, want)
	}
}

// Mask half of the TS case "should reject unsupported URL editing input and
// masks". The URL half is NOT made: TS rejects a URL file without a media
// type (media type "image/*" not passed as inline bytes), Go infers the media
// type from the URL path (deliberate, pinned by
// TestR66IntegratorVertexImageURLMediaTypeFromPath), so a URL input is sent
// as fileData. Documented difference, proposed N/A for the URL half.
// TS: packages/google-vertex/src/google-vertex-image-model.test.ts :: GoogleVertexImageModel > doGenerate > should reject unsupported URL editing input and masks
func TestTSPortImageRejectsMask(t *testing.T) {
	m, tr := tsiModel(t, "gemini-2.5-flash-image")
	_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Edit this image",
		Mask:   &provider.ImageFile{Type: "file", Data: []byte("mask-image"), MediaType: "image/png"},
	})
	if err == nil || !strings.Contains(err.Error(), "Gemini image models do not support mask-based image editing.") {
		t.Fatalf("mask: err = %v", err)
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("requests = %d, want none", len(tr.reqs))
	}
}
