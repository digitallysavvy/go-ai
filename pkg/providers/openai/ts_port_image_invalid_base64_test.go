//go:build tsportred

package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Findings, not credited: the TS cases below answer with b64_json strings
// that are not valid base64 ("edited-base64-image-1", "image"). TS keeps the
// string and never decodes it, so the case passes. The Go ImageResult carries
// decoded bytes, so convertResponse fails with the atob error. The replay
// skips both cases for this reason (wire_run.go "TS test data is not valid
// base64"). The tests keep the original inputs and expectations and fail
// until the difference is ruled on. Run with -tags tsportred.
// The row keys: openai-image-model.test.ts "doGenerate - image editing >
// should return usage information for edited images" and
// openai-forward-compatible-defaults.test.ts "uses GPT Image family defaults
// for gpt-image-99".

func TestTSPortRedImageEditUsageInvalidBase64(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images/edits" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"created":1733837122,"data":[{"b64_json":"edited-base64-image-1"}],"usage":{"input_tokens":25,"output_tokens":0,"total_tokens":25}}`))
	}))
	defer srv.Close()
	m, _ := New(Config{APIKey: "test-api-key", BaseURL: srv.URL + "/v1"}).ImageModel("gpt-image-1")
	n := 1
	res, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "A cute baby sea otter",
		Files:  []provider.ImageFile{{MediaType: "image/png", Data: []byte{137, 80, 78, 71}}},
		N:      &n,
	})
	if err != nil {
		t.Fatalf("TS resolves with the string passed through; Go error: %v", err)
	}
	if res.Usage.InputTokens != 25 || res.Usage.OutputTokens != 0 || res.Usage.TotalTokens != 25 {
		t.Fatalf("usage = %+v, want 25/0/25", res.Usage)
	}
}

func TestTSPortRedForwardCompatibleGPTImage99(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["response_format"] != nil {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"response_format is not supported"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"created":1,"data":[{"b64_json":"image"},{"b64_json":"image"}]}`))
	}))
	defer srv.Close()
	m, _ := New(Config{APIKey: "test-api-key", BaseURL: srv.URL + "/v1"}).ImageModel("gpt-image-99")
	if got := m.(interface{ MaxImagesPerCall() int }).MaxImagesPerCall(); got != 10 {
		t.Fatalf("maxImagesPerCall = %d, want 10", got)
	}
	n := 2
	if _, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "A black square.", N: &n}); err != nil {
		t.Fatalf("TS resolves; Go error: %v", err)
	}
}
