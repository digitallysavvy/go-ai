package assemblyai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r102clsaSubmit transcribes with the given providerOptions value and returns
// the submitted /v2/transcript body.
func r102clsaSubmit(t *testing.T, value interface{}) map[string]interface{} {
	t.Helper()
	s := portprovcTranscriptionSetup(t)
	m, err := s.provider.TranscriptionModel("assemblyai-stt-3-7")
	if err != nil {
		t.Fatal(err)
	}
	opts := &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav"}
	if value != nil {
		opts.ProviderOptions = map[string]interface{}{"assemblyai": value}
	}
	if _, err := m.DoTranscribe(context.Background(), opts); err != nil {
		t.Fatalf("DoTranscribe(%#v): %v", value, err)
	}
	return s.submit
}

// Class A: a typed nil pointer, a nil map and a pointer to a zero struct are
// absent options.
func TestR102clsaTranscriptionNilOptionsAreAbsent(t *testing.T) {
	want := r102clsaSubmit(t, nil)
	for name, v := range map[string]interface{}{
		"typed nil pointer": (*TranscriptionModelOptions)(nil),
		"nil map":           map[string]interface{}(nil),
		"nil string map":    map[string]string(nil),
		"zero struct ptr":   &TranscriptionModelOptions{},
		"zero struct":       TranscriptionModelOptions{},
	} {
		if got := r102clsaSubmit(t, v); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: body = %v, want %v", name, got, want)
		}
	}
}

func TestR102clsaSpeechNilOptionsAreAbsent(t *testing.T) {
	for name, v := range map[string]interface{}{
		"typed nil pointer": (*SpeechModelOptions)(nil),
		"nil map":           map[string]interface{}(nil),
		"zero struct ptr":   &SpeechModelOptions{},
	} {
		got, err := parseSpeechOptions(map[string]interface{}{"assemblyai": v})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got != nil && !reflect.DeepEqual(*got, SpeechModelOptions{}) {
			t.Errorf("%s: opts = %+v", name, got)
		}
	}
}

// Class B: keys match exactly; zod strips an unknown (here: differently cased)
// key, so it must not reach the wire.
func TestR102clsaTranscriptionKeysAreCaseSensitive(t *testing.T) {
	body := r102clsaSubmit(t, map[string]interface{}{
		"AudioEndAt":               float64(5),
		"SPEAKERLABELS":            true,
		"punctuate":                true,
		"LanguageDetectionOptions": map[string]interface{}{"fallbackLanguage": "en"},
		"speakerOptions":           map[string]interface{}{"MinSpeakersExpected": float64(2), "maxSpeakersExpected": float64(3)},
	})
	for _, k := range []string{"audio_end_at", "speaker_labels", "language_detection_options"} {
		if _, ok := body[k]; ok {
			t.Errorf("%s reached the wire: %v", k, body)
		}
	}
	if body["punctuate"] != true {
		t.Errorf("exact key lost: %v", body)
	}
	so, _ := body["speaker_options"].(map[string]interface{})
	if _, ok := so["min_speakers_expected"]; ok || so["max_speakers_expected"] != float64(3) {
		t.Errorf("nested key case: %v", body["speaker_options"])
	}
}

func TestR102clsaSpeechKeysAreCaseSensitive(t *testing.T) {
	got, err := parseSpeechOptions(map[string]interface{}{"assemblyai": map[string]interface{}{"Encoding": "mp3", "container": "wav"}})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Encoding != "" || got.Container != "wav" {
		t.Fatalf("opts = %+v", got)
	}
}

// Class C: the typed struct and the equivalent map give the same body.
func TestR102clsaTranscriptionTypedStructEqualsMap(t *testing.T) {
	yes, n := true, 5
	typed := r102clsaSubmit(t, &TranscriptionModelOptions{
		AudioEndAt: &n, SpeakerLabels: &yes, KeytermsPrompt: []string{"a"},
		SpeakerOptions: &SpeakerOptions{MaxSpeakersExpected: &n},
		CustomSpelling: []CustomSpelling{{From: []string{"x"}, To: "y"}},
	})
	mapped := r102clsaSubmit(t, map[string]interface{}{
		"audioEndAt": 5, "speakerLabels": true, "keytermsPrompt": []string{"a"},
		"speakerOptions": map[string]interface{}{"maxSpeakersExpected": 5},
		"customSpelling": []map[string]interface{}{{"from": []string{"x"}, "to": "y"}},
	})
	if !reflect.DeepEqual(typed, mapped) {
		t.Fatalf("typed %v\nmap   %v", typed, mapped)
	}
	if typed["audio_end_at"] == nil {
		t.Fatalf("typed struct ignored: %v", typed)
	}
}

// Same validation errors for the typed struct and the map.
func TestR102clsaTypedStructValidatesLikeMap(t *testing.T) {
	_, typedErr := parseSpeechOptions(map[string]interface{}{"assemblyai": &SpeechModelOptions{Encoding: "bogus"}})
	_, mapErr := parseSpeechOptions(map[string]interface{}{"assemblyai": map[string]interface{}{"encoding": "bogus"}})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("typed %v, map %v", typedErr, mapErr)
	}
}

// S7: TS has no default model; an empty ID is sent as given.
func TestR102clsaEmptyModelIDHasNoDefault(t *testing.T) {
	s := portprovcTranscriptionSetup(t)
	portprovcTranscribe(t, s, "", nil)
	if !reflect.DeepEqual(s.submit["speech_models"], []interface{}{""}) {
		t.Fatalf("speech_models = %v", s.submit["speech_models"])
	}
}
