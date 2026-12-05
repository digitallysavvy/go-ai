package google

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS doStartBatch computes displayName (calling generateId) before it
// prepares any request, so a request that fails to prepare still consumed one
// id.
func TestR100provg3BatchGeneratesIDBeforePreparingRequests(t *testing.T) {
	calls := 0
	p := New(Config{APIKey: "k", GenerateID: func() string { calls++; return "id" }})
	_, err := p.ExperimentalBatch().DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{{
			Type: provider.BatchRequestTypeImage,
			Image: &provider.ImageBatchV4Request{
				ID: "i", ModelID: "gemini-2.5-flash",
				Options: provider.ImageGenerateOptions{Prompt: "x", Mask: &provider.ImageFile{Data: []byte("x")}},
			},
		}},
	})
	if err == nil {
		t.Fatal("want error")
	}
	if calls != 1 {
		t.Fatalf("generateId calls = %d, want 1", calls)
	}
}

// TS google-model-catalog.ts lists these IDs; each has a constant.
func TestR100provg3CatalogIDConstants(t *testing.T) {
	for const_, want := range map[string]string{
		ModelGemini25FlashLitePreview0617: "gemini-2.5-flash-lite-preview-06-17",
		ModelGemini35LiveTranslatePreview: "gemini-3.5-live-translate-preview",
	} {
		if const_ != want {
			t.Errorf("constant %q, want %q", const_, want)
		}
	}
}

func TestR100provg3TranscriptionNilOptionValuesRejected(t *testing.T) {
	for _, key := range []string{"languageCodes", "customVocabulary", "wordTimestamp", "diarization", "mode"} {
		_, err := parseTranscriptionModelOptionsChecked(map[string]interface{}{"google": map[string]interface{}{key: nil}})
		if err == nil {
			t.Errorf("%s: nil accepted", key)
		}
	}
	if _, err := parseTranscriptionModelOptionsChecked(map[string]interface{}{"google": map[string]interface{}{}}); err != nil {
		t.Error(err)
	}
}
