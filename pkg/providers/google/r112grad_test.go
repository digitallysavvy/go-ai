package google

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS google-transcription-model.test.ts: the streaming-only error names
// streamTranscription (f958ef0e21).
func TestR112GradTranscriptionStreamingOnlyMessageNamesStreamTranscription(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	model, err := p.TranscriptionModel(ModelGemini35TranscribeLive)
	if err != nil {
		t.Fatal(err)
	}
	_, err = model.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1}, MimeType: "audio/wav"})
	if err == nil || !strings.Contains(err.Error(), "Use ai.StreamTranscription, or a unary model such as") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "Experimental") {
		t.Fatalf("err still names the experimental function: %v", err)
	}
}

// TS "should be created by the provider speech translation factory" and
// "should still be created by the deprecated translation factory".
func TestR112GradSpeechTranslationFactories(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	for name, factory := range map[string]func(string) (provider.SpeechTranslationModel, error){
		"SpeechTranslation": p.SpeechTranslation,
		"Translation":       p.Translation, //nolint:staticcheck // deprecated factory must keep working
	} {
		m, err := factory("gemini-3.5-live-translate-preview")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.Provider() != "google.generative-ai.speech-translation" || m.ModelID() != "gemini-3.5-live-translate-preview" {
			t.Fatalf("%s: provider=%q model=%q", name, m.Provider(), m.ModelID())
		}
	}
}
