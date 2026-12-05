package fishaudio

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Round 102 zoda: fishAudioSpeechModelOptionsSchema and
// fishAudioTranscriptionModelOptionsSchema applied to typed option structs.

func r102zodaIsInvalidArgument(err error) bool {
	var invalid *providererrors.InvalidArgumentError
	return errors.As(err, &invalid)
}

func TestR102zodaTypedSpeechOptionsAreValidated(t *testing.T) {
	bad := "x"
	i := func(v int) *int { return &v }
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		opts interface{}
	}{
		{"referenceId number", SpeechModelOptions{ReferenceID: 5}},
		{"referenceId array of numbers", &SpeechModelOptions{ReferenceID: []int{1}}},
		{"latency enum", &SpeechModelOptions{Latency: bad}},
		{"mp3Bitrate literal", SpeechModelOptions{Mp3Bitrate: i(100)}},
		{"opusBitrate literal", SpeechModelOptions{OpusBitrate: i(1)}},
		{"temperature range", SpeechModelOptions{Temperature: f(2)}},
		{"chunkLength range", SpeechModelOptions{ChunkLength: i(50)}},
		{"minChunkLength range", SpeechModelOptions{MinChunkLength: i(101)}},
		{"sampleRate positive", SpeechModelOptions{SampleRate: i(0)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateSpeechOptions(map[string]interface{}{"fishAudio": c.opts})
			if !r102zodaIsInvalidArgument(err) {
				t.Fatalf("err = %v, want InvalidArgumentError", err)
			}
		})
	}
	valid := []interface{}{
		SpeechModelOptions{},
		&SpeechModelOptions{ReferenceID: "voice", Latency: "low", Mp3Bitrate: i(128), ChunkLength: i(200), Temperature: f(0.5)},
		&SpeechModelOptions{ReferenceID: []string{"a", "b"}, Features: []string{"quality-guard"}},
	}
	for n, opts := range valid {
		if err := validateSpeechOptions(map[string]interface{}{"fishAudio": opts}); err != nil {
			t.Fatalf("valid %d: err = %v", n, err)
		}
	}
}

func TestR102zodaTypedNilPointerIsAbsent(t *testing.T) {
	var speech *SpeechModelOptions
	var transcription *TranscriptionModelOptions
	if err := validateSpeechOptions(map[string]interface{}{"fishAudio": speech}); err != nil {
		t.Fatalf("speech: %v", err)
	}
	if err := validateTranscriptionOptions(map[string]interface{}{"fishAudio": transcription}); err != nil {
		t.Fatalf("transcription: %v", err)
	}
}

func TestR102zodaTypedTranscriptionOptionsAreValidated(t *testing.T) {
	if err := validateTranscriptionOptions(map[string]interface{}{"fishAudio": &TranscriptionModelOptions{Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := validateTranscriptionOptions(map[string]interface{}{"fishAudio": map[string]interface{}{"ignoreTimestamps": "yes"}}); !r102zodaIsInvalidArgument(err) {
		t.Fatalf("err = %v, want InvalidArgumentError", err)
	}
}

func TestR102zodaUndeclaredKeyCaseIsIgnored(t *testing.T) {
	// "Latency" / "TopP" are not declared by the zod object.
	speech := extractSpeechModelOptions(map[string]interface{}{"fishAudio": map[string]interface{}{
		"Latency": "low", "TopP": 0.5, "temperature": 0.25,
	}})
	if speech == nil || speech.Latency != "" || speech.TopP != nil || speech.Temperature == nil || *speech.Temperature != 0.25 {
		t.Fatalf("speech options = %+v", speech)
	}
	transcription := extractTranscriptionModelOptions(map[string]interface{}{"fishAudio": map[string]interface{}{"Language": "en"}})
	if transcription == nil || transcription.Language != "" {
		t.Fatalf("transcription options = %+v", transcription)
	}
}
