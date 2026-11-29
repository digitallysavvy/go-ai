package fishaudio

import (
	"reflect"
	"testing"
)

func r102clsbPtr[T any](v T) *T { return &v }

func TestR102clsbFishAudioTypedNilAndKeys(t *testing.T) {
	for i, v := range []interface{}{nil, (*SpeechModelOptions)(nil), (*TranscriptionModelOptions)(nil), map[string]interface{}(nil), []string(nil)} {
		po := map[string]interface{}{"fishAudio": v}
		if err := validateSpeechOptions(po); err != nil {
			t.Errorf("case %d speech: %v", i, err)
		}
		if err := validateTranscriptionOptions(po); err != nil {
			t.Errorf("case %d transcription: %v", i, err)
		}
		if o := extractSpeechModelOptions(po); o != nil && !reflect.DeepEqual(*o, SpeechModelOptions{}) {
			t.Errorf("case %d: absent options produced %+v", i, o)
		}
	}
	o := extractSpeechModelOptions(map[string]interface{}{"fishAudio": map[string]interface{}{"Latency": "low", "TEMPERATURE": 0.5, "topP": 0.3}})
	if o == nil || o.Latency != "" || o.Temperature != nil || o.TopP == nil {
		t.Errorf("exact keys only: %+v", o)
	}
	to := extractTranscriptionModelOptions(map[string]interface{}{"fishAudio": map[string]interface{}{"Language": "en", "IgnoreTimestamps": true}})
	if to == nil || to.Language != "" || to.IgnoreTimestamps != nil {
		t.Errorf("exact transcription keys only: %+v", to)
	}
}

func TestR102clsbFishAudioTypedMatchesMap(t *testing.T) {
	typed := &SpeechModelOptions{Temperature: r102clsbPtr(5.0), Latency: "bogus"}
	asMap := map[string]interface{}{"temperature": 5.0, "latency": "bogus"}
	e1 := validateSpeechOptions(map[string]interface{}{"fishAudio": typed})
	e2 := validateSpeechOptions(map[string]interface{}{"fishAudio": asMap})
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Fatalf("typed %v, map %v", e1, e2)
	}
	tt := &TranscriptionModelOptions{Language: "en", IgnoreTimestamps: r102clsbPtr(true)}
	tm := map[string]interface{}{"language": "en", "ignoreTimestamps": true}
	if !reflect.DeepEqual(extractTranscriptionModelOptions(map[string]interface{}{"fishAudio": tt}), extractTranscriptionModelOptions(map[string]interface{}{"fishAudio": tm})) {
		t.Fatal("typed and map transcription options differ")
	}
	s1 := extractSpeechModelOptions(map[string]interface{}{"fishAudio": &SpeechModelOptions{Latency: "low", Features: []string{"a"}, TopP: r102clsbPtr(0.3)}})
	s2 := extractSpeechModelOptions(map[string]interface{}{"fishAudio": map[string]interface{}{"latency": "low", "features": []interface{}{"a"}, "topP": 0.3}})
	if !reflect.DeepEqual(s1, s2) {
		t.Fatalf("%+v vs %+v", s1, s2)
	}
}
