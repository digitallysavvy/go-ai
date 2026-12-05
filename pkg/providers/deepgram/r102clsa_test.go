package deepgram

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clsaSpeechQuery(t *testing.T, value interface{}) map[string]string {
	t.Helper()
	m := NewSpeechModel(New(Config{APIKey: "k"}), "aura-2-thalia-en")
	opts := &provider.SpeechGenerateOptions{Text: "hi"}
	if value != nil {
		opts.ProviderOptions = map[string]interface{}{"deepgram": value}
	}
	q, _, err := m.buildArgs(opts)
	if err != nil {
		t.Fatalf("buildArgs(%#v): %v", value, err)
	}
	return q.vals
}

func r102clsaTranscriptionQuery(t *testing.T, value interface{}) map[string][]string {
	t.Helper()
	m := NewTranscriptionModel(New(Config{APIKey: "k"}), "nova-3")
	opts := &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav"}
	if value != nil {
		opts.ProviderOptions = map[string]interface{}{"deepgram": value}
	}
	return m.buildQueryParams(opts)
}

// Class A.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	wantS := r102clsaSpeechQuery(t, nil)
	wantT := r102clsaTranscriptionQuery(t, nil)
	for name, v := range map[string]interface{}{
		"typed nil speech ptr":        (*SpeechModelOptions)(nil),
		"typed nil transcription ptr": (*TranscriptionModelOptions)(nil),
		"nil map":                     map[string]interface{}(nil),
		"zero speech ptr":             &SpeechModelOptions{},
		"zero transcription ptr":      &TranscriptionModelOptions{},
	} {
		if got := r102clsaSpeechQuery(t, v); !reflect.DeepEqual(got, wantS) {
			t.Errorf("speech %s: %v, want %v", name, got, wantS)
		}
		if got := r102clsaTranscriptionQuery(t, v); !reflect.DeepEqual(got, wantT) {
			t.Errorf("transcription %s: %v, want %v", name, got, wantT)
		}
		if err := validateSpeechOptions(map[string]interface{}{"deepgram": v}); err != nil {
			t.Errorf("validate speech %s: %v", name, err)
		}
		if err := validateTranscriptionOptions(map[string]interface{}{"deepgram": v}); err != nil {
			t.Errorf("validate transcription %s: %v", name, err)
		}
	}
}

// Class B: zod strips a key that is not exactly a schema key.
func TestR102clsaKeysAreCaseSensitive(t *testing.T) {
	q := r102clsaTranscriptionQuery(t, map[string]interface{}{"Diarize": true, "SmartFormat": true, "punctuate": true})
	if _, ok := q["diarize"]; ok {
		t.Errorf("Diarize reached the query: %v", q)
	}
	if _, ok := q["smart_format"]; ok {
		t.Errorf("SmartFormat reached the query: %v", q)
	}
	if !reflect.DeepEqual(q["punctuate"], []string{"true"}) {
		t.Errorf("exact key lost: %v", q)
	}
	sq := r102clsaSpeechQuery(t, map[string]interface{}{"Encoding": "mulaw", "SampleRate": 8000, "container": "wav"})
	if sq["encoding"] == "mulaw" || sq["sample_rate"] != "" {
		t.Errorf("speech query = %v", sq)
	}
}

// Class C: the typed struct and the map give the same query.
func TestR102clsaTypedStructEqualsMap(t *testing.T) {
	yes := true
	typed := r102clsaTranscriptionQuery(t, &TranscriptionModelOptions{Diarize: &yes, Language: "en", Keyterm: "x"})
	mapped := r102clsaTranscriptionQuery(t, map[string]interface{}{"diarize": true, "language": "en", "keyterm": "x"})
	if !reflect.DeepEqual(typed, mapped) || !reflect.DeepEqual(typed["diarize"], []string{"true"}) {
		t.Fatalf("typed %v\nmap   %v", typed, mapped)
	}
	rate := 16000
	st := r102clsaSpeechQuery(t, &SpeechModelOptions{Encoding: "linear16", SampleRate: &rate})
	sm := r102clsaSpeechQuery(t, map[string]interface{}{"encoding": "linear16", "sampleRate": 16000})
	if !reflect.DeepEqual(st, sm) || st["sample_rate"] != "16000" {
		t.Fatalf("typed %v\nmap   %v", st, sm)
	}
}

func TestR102clsaTypedStructValidatesLikeMap(t *testing.T) {
	typedErr := validateSpeechOptions(map[string]interface{}{"deepgram": &SpeechModelOptions{Encoding: ""}})
	if typedErr != nil {
		t.Fatalf("zero value rejected: %v", typedErr)
	}
	badT := validateTranscriptionOptions(map[string]interface{}{"deepgram": &TranscriptionModelOptions{Streaming: &StreamingOptions{Channels: r102clsaInt(-1)}}})
	badM := validateTranscriptionOptions(map[string]interface{}{"deepgram": map[string]interface{}{"streaming": map[string]interface{}{"channels": -1}}})
	if (badT == nil) != (badM == nil) || (badT != nil && badT.Error() != badM.Error()) {
		t.Fatalf("typed %v, map %v", badT, badM)
	}
}

func r102clsaInt(i int) *int { return &i }
