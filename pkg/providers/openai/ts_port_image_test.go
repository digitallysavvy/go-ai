package openai

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of cases of packages/openai/src/image/openai-image-model.test.ts.
// Go idiom: `undefined` capabilities are a nil *bool.

// TS: packages/openai/src/image/openai-image-model.test.ts :: image editing capabilities > advertises file and mask support for %s
func TestTSPortImageAdvertisesFileAndMaskSupport(t *testing.T) {
	for _, id := range []string{
		"dall-e-2", "gpt-image-1", "gpt-image-1-mini", "gpt-image-1.5", "gpt-image-2",
		"gpt-image-2.6-flare", "gpt-image-2.6-sunburst", "gpt-image-2.5-flare", "gpt-image-2.5-flare-2026-09-08",
		"gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst-2026-09-08", "chatgpt-image-latest",
	} {
		t.Run(id, func(t *testing.T) {
			m := NewImageModel(New(Config{APIKey: "test-api-key"}), id)
			if f := m.SupportsFileInputs(); f == nil || !*f {
				t.Errorf("SupportsFileInputs = %v", f)
			}
			if f := m.SupportsMaskInputs(); f == nil || !*f {
				t.Errorf("SupportsMaskInputs = %v", f)
			}
		})
	}
}

// TS: packages/openai/src/image/openai-image-model.test.ts :: image editing capabilities > advertises that dall-e-3 does not support editing inputs
func TestTSPortImageDallE3DoesNotSupportEditingInputs(t *testing.T) {
	m := NewImageModel(New(Config{APIKey: "test-api-key"}), "dall-e-3")
	if f := m.SupportsFileInputs(); f == nil || *f {
		t.Errorf("SupportsFileInputs = %v, want false", f)
	}
	if f := m.SupportsMaskInputs(); f == nil || *f {
		t.Errorf("SupportsMaskInputs = %v, want false", f)
	}
}

// TS: packages/openai/src/image/openai-image-model.test.ts :: image editing capabilities > leaves editing support unknown for %s
func TestTSPortImageLeavesEditingSupportUnknown(t *testing.T) {
	for _, id := range []string{"custom-image-model", "gpt-image-custom", "chatgpt-image-custom"} {
		t.Run(id, func(t *testing.T) {
			m := NewImageModel(New(Config{APIKey: "test-api-key"}), id)
			if m.SupportsFileInputs() != nil || m.SupportsMaskInputs() != nil {
				t.Errorf("want nil capabilities, got %v / %v", m.SupportsFileInputs(), m.SupportsMaskInputs())
			}
		})
	}
}

// TS: packages/openai/src/image/openai-image-model.test.ts :: doGenerate > should respect maxImagesPerCall setting
func TestTSPortImageRespectsMaxImagesPerCall(t *testing.T) {
	for id, want := range map[string]int{"dall-e-2": 10, "gpt-image-99": 10, "unknown-model": 1} {
		if got := NewImageModel(New(Config{APIKey: "test-api-key"}), id).MaxImagesPerCall(); got != want {
			t.Errorf("%s: MaxImagesPerCall = %d, want %d", id, got, want)
		}
	}
}

func tsportImageEditCall(t *testing.T, mask bool, providerOpts map[string]interface{}) (int32, error) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"created":1,"data":[{"b64_json":"aGk="}]}`))
	}))
	defer srv.Close()
	m := NewImageModel(New(Config{APIKey: "test-api-key", BaseURL: srv.URL}), "gpt-image-2.6-flare")
	n := 1
	png := provider.ImageFile{Type: "file", MediaType: "image/png", Data: []byte{137, 80, 78, 71}}
	opts := &provider.ImageGenerateOptions{Prompt: "A cute baby sea otter", Files: []provider.ImageFile{png}, N: &n, Size: "1024x1024",
		ProviderOptions: map[string]interface{}{"openai": providerOpts}}
	if mask {
		opts.Mask = &png
	}
	_, err := m.DoGenerate(t.Context(), opts)
	return atomic.LoadInt32(&calls), err
}

// TS: packages/openai/src/image/openai-image-model.test.ts :: doGenerate - GPT Image 2.6 options > should reject gif for edits
func TestTSPortImageRejectsGifForEdits(t *testing.T) {
	if _, err := tsportImageEditCall(t, false, map[string]interface{}{"outputFormat": "gif"}); err == nil {
		t.Fatal("want an error")
	}
}

// TS: packages/openai/src/image/openai-image-model.test.ts :: doGenerate - GPT Image 2.6 options > should throw when markup and mask are both provided
func TestTSPortImageRejectsMarkupWithMask(t *testing.T) {
	calls, err := tsportImageEditCall(t, true, map[string]interface{}{"markup": "data:image/png;base64,iVBORw0KGgo="})
	if err == nil || !strings.Contains(err.Error(), "`markup` cannot be combined with `mask`.") {
		t.Fatalf("err = %v", err)
	}
	if calls != 0 {
		t.Fatalf("server calls = %d, want 0", calls)
	}
}
