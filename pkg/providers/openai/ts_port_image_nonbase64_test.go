package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The recorded TS image tests answer with b64_json values that are not
// base64 ("image", "edited-base64-image-1"); TS returns the strings as given
// and decodes them only when bytes are asked for. Go keeps the strings in
// Base64Images, leaves the matching Images entries nil, and ai.GenerateImage
// reports the decode error when it needs the bytes.
func openaiImageOddBase64(t *testing.T, wantPath, body string, opts *provider.ImageGenerateOptions, modelID string) (*types.ImageResult, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wantPath {
			t.Errorf("path = %q, want %q", r.URL.Path, wantPath)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "test-api-key", BaseURL: srv.URL}).ImageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	return m.DoGenerate(context.Background(), opts)
}

// TS: packages/openai/src/openai-forward-compatible-defaults.test.ts :: OpenAI forward-compatible model-family defaults > uses GPT Image family defaults for gpt-image-99
func TestTSPortOpenAIImageGPTImage99NonBase64Data(t *testing.T) {
	n := 2
	res, err := openaiImageOddBase64(t, "/images/generations",
		`{"created":1,"data":[{"b64_json":"image"},{"b64_json":"image"}]}`,
		&provider.ImageGenerateOptions{Prompt: "A black square.", N: &n}, "gpt-image-99")
	t.Logf("Go result for b64_json %q: err=%v", "image", err)
	if err != nil {
		t.Fatalf("TS returns images [image image]; Go failed: %v", err)
	}
	if len(res.Base64Images) != 2 || res.Base64Images[0] != "image" || res.Base64Images[1] != "image" {
		t.Errorf("Base64Images = %v, want [image image] (TS result.images)", res.Base64Images)
	}
	if len(res.Images) != 2 || res.Images[0] != nil || res.Images[1] != nil || res.Image != nil {
		t.Errorf("Images = %v, Image = %v: undecodable strings must not become bytes", res.Images, res.Image)
	}
}

// TS: packages/openai/src/image/openai-image-model.test.ts :: doGenerate - image editing > should return usage information for edited images
func TestTSPortOpenAIImageEditUsageNonBase64Data(t *testing.T) {
	n := 1
	res, err := openaiImageOddBase64(t, "/images/edits",
		`{"created":1733837122,"data":[{"b64_json":"edited-base64-image-1"}],"usage":{"input_tokens":25,"output_tokens":0,"total_tokens":25}}`,
		&provider.ImageGenerateOptions{Prompt: "A cute baby sea otter", N: &n, Files: []provider.ImageFile{{Type: "file", MediaType: "image/png", Data: []byte{0x89, 'P', 'N', 'G'}}}}, "gpt-image-1")
	t.Logf("Go result for b64_json %q: err=%v", "edited-base64-image-1", err)
	if err != nil {
		t.Fatalf("TS returns images [edited-base64-image-1] with usage 25/0/25; Go failed: %v", err)
	}
	if len(res.Base64Images) != 1 || res.Base64Images[0] != "edited-base64-image-1" {
		t.Errorf("Base64Images = %v", res.Base64Images)
	}
	if len(res.Images) != 1 || res.Images[0] != nil {
		t.Errorf("Images = %v: an undecodable string must not become bytes", res.Images)
	}
	u := res.Usage
	if u.InputTokens != 25 || u.OutputTokens != 0 || u.TotalTokens != 25 {
		t.Errorf("usage = %+v, want 25/0/25", u)
	}
}
