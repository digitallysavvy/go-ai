package elevenlabs

import (
	"reflect"
	"testing"
)

func r102clsbPtr[T any](v T) *T { return &v }

func TestR102clsbTypedNilOptionsAreAbsent(t *testing.T) {
	absent := []interface{}{
		nil,
		(*TranscriptionModelOptions)(nil),
		(*SpeechModelOptions)(nil),
		map[string]interface{}(nil),
		[]string(nil),
	}
	for i, v := range absent {
		po := map[string]interface{}{"elevenlabs": v}
		if err := validateTranscriptionOptions(po); err != nil {
			t.Errorf("case %d: transcription validate: %v", i, err)
		}
		if err := validateSpeechProviderOptions(po); err != nil {
			t.Errorf("case %d: speech validate: %v", i, err)
		}
		if _, present, _ := extractTranscriptionOptions(po); present {
			t.Errorf("case %d: transcription options present, want absent (TS undefined)", i)
		}
		if _, has := extractSpeechModelOptions(po); has {
			t.Errorf("case %d: speech options present, want absent", i)
		}
	}
	// A pointer to a zero struct is present (an empty object).
	po := map[string]interface{}{"elevenlabs": &TranscriptionModelOptions{}}
	if _, present, _ := extractTranscriptionOptions(po); !present {
		t.Error("pointer to zero struct must be present")
	}
}

func TestR102clsbTranscriptionOptionKeysAreExact(t *testing.T) {
	opts, present, hasStreaming := extractTranscriptionOptions(map[string]interface{}{"elevenlabs": map[string]interface{}{
		"LanguageCode": "en", "NUMSPEAKERS": 3, "Diarize": false, "SourceUrl": "https://x",
		"streaming": map[string]interface{}{"CommitStrategy": "vad", "PreviousText": "hi", "includeTimestamps": true},
	}})
	if !present || !hasStreaming {
		t.Fatalf("present=%v hasStreaming=%v", present, hasStreaming)
	}
	if opts.LanguageCode != nil || opts.NumSpeakers != nil || opts.SourceURL != nil {
		t.Errorf("wrongly-cased top-level keys were applied: %+v", opts)
	}
	if opts.Diarize == nil || !*opts.Diarize {
		t.Errorf("Diarize must keep its default true, got %v", opts.Diarize)
	}
	if opts.Streaming == nil || opts.Streaming.CommitStrategy != "" || opts.Streaming.PreviousText != nil {
		t.Errorf("wrongly-cased streaming keys were applied: %+v", opts.Streaming)
	}
	if opts.Streaming.IncludeTimestamps == nil || !*opts.Streaming.IncludeTimestamps {
		t.Error("exact streaming key must apply")
	}
}

func TestR102clsbTypedTranscriptionMatchesMap(t *testing.T) {
	typed := &TranscriptionModelOptions{NumSpeakers: r102clsbPtr(99)}
	asMap := map[string]interface{}{"numSpeakers": 99}
	e1 := validateTranscriptionOptions(map[string]interface{}{"elevenlabs": typed})
	e2 := validateTranscriptionOptions(map[string]interface{}{"elevenlabs": asMap})
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Fatalf("typed %v, map %v: want the same validation error", e1, e2)
	}
	typed2 := TranscriptionModelOptions{Streaming: &StreamingOptions{Keyterms: []string{"aaaaaaaaaaaaaaaaaaaaaaaaa"}}}
	if validateTranscriptionOptions(map[string]interface{}{"elevenlabs": typed2}) == nil {
		t.Fatal("typed streaming keyterm over 20 chars must be rejected like the map form")
	}
	if validateTranscriptionOptions(map[string]interface{}{"elevenlabs": "nope"}) == nil {
		t.Fatal("a non-object value must be rejected")
	}
}

func TestR102clsbTypedSpeechMatchesMap(t *testing.T) {
	cases := []struct {
		name  string
		typed SpeechModelOptions
		asMap map[string]interface{}
	}{
		{"seed", SpeechModelOptions{Seed: r102clsbPtr(-1.0)}, map[string]interface{}{"seed": -1.0}},
		{"stability", SpeechModelOptions{VoiceSettings: &SpeechVoiceSettings{Stability: r102clsbPtr(2.0)}}, map[string]interface{}{"voiceSettings": map[string]interface{}{"stability": 2.0}}},
		{"normalization", SpeechModelOptions{ApplyTextNormalization: "bogus"}, map[string]interface{}{"applyTextNormalization": "bogus"}},
		{"streaming", SpeechModelOptions{Streaming: &StreamingSpeechOptions{InactivityTimeout: r102clsbPtr(999)}}, map[string]interface{}{"streaming": map[string]interface{}{"inactivityTimeout": 999}}},
		{"dialogue", SpeechModelOptions{Dialogue: &DialogueOptions{Voices: []string{}}}, map[string]interface{}{"dialogue": map[string]interface{}{"voices": []interface{}{}}}},
	}
	for _, c := range cases {
		e1 := validateSpeechProviderOptions(map[string]interface{}{"elevenlabs": c.typed})
		e2 := validateSpeechProviderOptions(map[string]interface{}{"elevenlabs": c.asMap})
		if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
			t.Errorf("%s: typed %v, map %v: want the same validation error", c.name, e1, e2)
		}
	}
	// Valid typed options equal the map form after extraction.
	typed := SpeechModelOptions{LanguageCode: "en", Seed: r102clsbPtr(5.0), PreviousRequestIDs: []string{"a"},
		VoiceSettings:                   &SpeechVoiceSettings{Stability: r102clsbPtr(0.5)},
		PronunciationDictionaryLocators: []PronunciationDictionaryLocator{{PronunciationDictionaryID: "d", VersionID: "v"}},
		Streaming:                       &StreamingSpeechOptions{EnableSSMLParsing: r102clsbPtr(true), OutputFormat: "mp3_44100_192"}}
	if err := validateSpeechProviderOptions(map[string]interface{}{"elevenlabs": typed}); err != nil {
		t.Fatalf("valid typed options rejected: %v", err)
	}
	asMap := map[string]interface{}{"languageCode": "en", "seed": 5.0, "previousRequestIds": []interface{}{"a"},
		"voiceSettings":                   map[string]interface{}{"stability": 0.5},
		"pronunciationDictionaryLocators": []interface{}{map[string]interface{}{"pronunciationDictionaryId": "d", "versionId": "v"}},
		"streaming":                       map[string]interface{}{"enableSsmlParsing": true, "outputFormat": "mp3_44100_192"}}
	got1, _ := extractSpeechModelOptions(map[string]interface{}{"elevenlabs": typed})
	got2, _ := extractSpeechModelOptions(map[string]interface{}{"elevenlabs": asMap})
	if !reflect.DeepEqual(got1, got2) {
		t.Fatalf("typed and map extraction differ:\n%+v\n%+v", got1, got2)
	}
}
