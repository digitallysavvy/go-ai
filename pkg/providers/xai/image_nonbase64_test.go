package xai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS returns b64_json strings undecoded when every item has one. A string that
// is not base64 stays in Base64Images, its Images entry is nil.
func TestXAIImageModelNonBase64ImagePassesThrough(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"not base64!"},{"b64_json":"Zm9v"}]}`))
	}))
	defer server.Close()
	model := NewImageModel(New(Config{APIKey: "k", BaseURL: server.URL + "/v1"}), ModelGrokImagineImage)
	res, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"})
	if err != nil {
		t.Fatalf("TS returns the strings untouched; Go failed: %v", err)
	}
	if len(res.Base64Images) != 2 || res.Base64Images[0] != "not base64!" || res.Base64Images[1] != "Zm9v" {
		t.Fatalf("Base64Images = %v", res.Base64Images)
	}
	if len(res.Images) != 2 || res.Images[0] != nil || string(res.Images[1]) != "foo" {
		t.Fatalf("Images = %v", res.Images)
	}
}

// TS XaiBatch#convertImageBatchResponse: all b64_json -> strings undecoded;
// when any item needs a download, each b64_json item is decoded and an
// invalid one throws.
func TestBatchImageNonBase64PassThrough(t *testing.T) {
	var all xaiImageResponse
	if err := json.Unmarshal([]byte(`{"data":[{"b64_json":"not base64!"},{"b64_json":"Zm9v"}]}`), &all); err != nil {
		t.Fatal(err)
	}
	b := NewBatch(New(Config{APIKey: "k"}))
	res, err := b.convertImageBatchResponse(context.Background(), all)
	if err != nil {
		t.Fatalf("all b64_json: TS returns the strings untouched; Go failed: %v", err)
	}
	if len(res.Base64Images) != 2 || res.Base64Images[0] != "not base64!" {
		t.Fatalf("Base64Images = %v", res.Base64Images)
	}
	if len(res.Images) != 2 || res.Images[0] != nil || string(res.Images[1]) != "foo" {
		t.Fatalf("Images = %v", res.Images)
	}

	var mixed xaiImageResponse
	if err := json.Unmarshal([]byte(`{"data":[{"b64_json":"not base64!"},{"url":"https://x.test/never.png"}]}`), &mixed); err != nil {
		t.Fatal(err)
	}
	if res, err := b.convertImageBatchResponse(context.Background(), mixed); err == nil {
		t.Fatalf("mixed: TS decodes every b64_json item and throws; got %+v", res)
	}
}
