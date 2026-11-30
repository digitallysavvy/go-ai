package assemblyai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// toLowerCase in JavaScript maps U+0130 (I with dot above) to "i" plus a
// combining dot, so it never produces the plain name Go's ToLower does: the
// language "İT" is not Italian, the format "AUDİO/PCM" is not audio/pcm.
func TestR111port2JSLowerCaseNotGoLowerCase(t *testing.T) {
	m := NewSpeechModel(New(Config{APIKey: "k"}), "m")
	body, warnings, err := m.buildSpeechBody(&provider.SpeechGenerateOptions{Text: "x", Language: "İT", OutputFormat: "MİP3"})
	if err != nil {
		t.Fatal(err)
	}
	if _, set := body["language"]; set {
		t.Errorf("language İT was mapped: %v", body["language"])
	}
	got := map[string]bool{}
	for _, w := range warnings {
		got[w.Feature] = true
	}
	if !got["language"] || !got["outputFormat"] {
		t.Errorf("warnings = %+v, want language and outputFormat", warnings)
	}
	// The ASCII spellings still match.
	body, warnings, _ = m.buildSpeechBody(&provider.SpeechGenerateOptions{Text: "x", Language: "IT", OutputFormat: "WAV"})
	if body["language"] != "italian" || body["container"] != "wav" || len(warnings) != 0 {
		t.Errorf("body %v warnings %v", body, warnings)
	}
	if _, err := assemblyAIStreamingAudioFormat(provider.AudioFormat{Type: "AUDİO/PCM"}); err == nil {
		t.Error("streaming format AUDİO/PCM accepted")
	}
	if _, err := assemblyAIStreamingAudioFormat(provider.AudioFormat{Type: "AUDIO/PCM"}); err != nil {
		t.Errorf("streaming format AUDIO/PCM: %v", err)
	}
}
