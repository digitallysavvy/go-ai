package openai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS "should be created by the provider speech translation factory (with
// realtime auth)" and "should still be created by the deprecated translation
// factory".
func TestR112GradSpeechTranslationFactories(t *testing.T) {
	server := newRealtimeTranscriptionTestServer(t)
	defer server.close()
	p := New(Config{APIKey: "test-key", BaseURL: server.ts.URL})
	for name, factory := range map[string]func(string) (provider.SpeechTranslationModel, error){
		"SpeechTranslation": p.SpeechTranslation,
		"Translation":       p.Translation, //nolint:staticcheck // deprecated factory must keep working
	} {
		m, err := factory("gpt-realtime-translate")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.Provider() != "openai.speech-translation" || m.ModelID() != "gpt-realtime-translate" {
			t.Fatalf("%s: provider=%q model=%q", name, m.Provider(), m.ModelID())
		}
	}
}
