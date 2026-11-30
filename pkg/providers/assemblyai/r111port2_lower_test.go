package assemblyai

import (
	"net/http"
	"net/http/httptest"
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

// The x-tts-* number headers are read with JavaScript's Number(): "NaN" and
// Go-only spellings ("nan", "inf", "1_0", hex floats) are not numbers (the
// metadata field is left out), 0x / 0o / 0b prefixes are.
func TestR111port2SpeechHeaderNumbersAreJSNumber(t *testing.T) {
	for value, want := range map[string]interface{}{
		"0x10": 16.0, "0b11": 3.0, "0o7": 7.0, " 12 ": 12.0, "1e3": 1000.0, "": 0.0, "Infinity": nil,
		"NaN": nil, "nan": nil, "inf": nil, "1_0": nil, "0x1p3": nil, "12abc": nil,
	} {
		srv := httpTestSpeechServer(t, map[string]string{"x-tts-audio-duration-ms": value})
		m := NewSpeechModel(New(Config{APIKey: "k", SpeechBaseURL: srv}), "m")
		res, err := m.DoGenerate(t.Context(), &provider.SpeechGenerateOptions{Text: "x"})
		if err != nil {
			t.Fatal(err)
		}
		meta, _ := res.ProviderMetadata["assemblyai"].(map[string]interface{})
		got, has := meta["audioDurationMs"]
		if value == "Infinity" {
			continue
		}
		if want == nil && has {
			t.Errorf("%q: audioDurationMs = %v, want none", value, got)
		}
		if want != nil && got != want {
			t.Errorf("%q: audioDurationMs = %v, want %v", value, got, want)
		}
	}
}

func httpTestSpeechServer(t *testing.T, headers map[string]string) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		_, _ = w.Write([]byte("audio"))
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}
