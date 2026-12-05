package assemblyai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS parseProviderOptions runs the speech schema on whatever is under
// providerOptions.assemblyai: a non-object and an out-of-enum value both throw
// InvalidArgumentError before any request. Go skipped the check for a
// non-map value and for a typed SpeechModelOptions (low: mistyped options).
func TestR100provcSpeechOptionsAreValidatedInEveryForm(t *testing.T) {
	flac, rate := "flac", 12345
	for name, value := range map[string]interface{}{
		"string":              "mp3",
		"number":              7,
		"array":               []interface{}{"mp3"},
		"typed encoding":      SpeechModelOptions{Encoding: flac},
		"typed pointer":       &SpeechModelOptions{Container: "ogg"},
		"typed sample rate":   SpeechModelOptions{SampleRate: &rate},
		"typed bit rate":      SpeechModelOptions{BitRate: &rate},
		"typed container ptr": &SpeechModelOptions{Container: "avi"},
	} {
		t.Run(name, func(t *testing.T) {
			s, p := portprovcSpeechSetup(t, 200, nil, portprovcAudio(), Config{})
			_, err := portprovcSpeechModel(t, p).DoGenerate(context.Background(), &provider.SpeechGenerateOptions{
				Text: "x", ProviderOptions: map[string]interface{}{"assemblyai": value},
			})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) {
				t.Fatalf("error = %v (%T), want InvalidArgumentError", err, err)
			}
			if len(s.calls) != 0 {
				t.Fatalf("calls = %d, want none", len(s.calls))
			}
		})
	}
}

// Valid typed options, and a typed nil pointer, still work.
func TestR100provcSpeechTypedOptionsStillAccepted(t *testing.T) {
	rate := 16000
	s, _ := portprovcSpeechBody(t, nil, provider.SpeechGenerateOptions{
		Text: "x", ProviderOptions: map[string]interface{}{"assemblyai": SpeechModelOptions{Encoding: "pcm_s16le", Container: "wav", SampleRate: &rate}},
	})
	if got := s.calls[0].body; got["encoding"] != "pcm_s16le" || got["container"] != "wav" || got["sample_rate"] != float64(16000) {
		t.Fatalf("body = %v", got)
	}
	var none *SpeechModelOptions
	s, _ = portprovcSpeechBody(t, nil, provider.SpeechGenerateOptions{Text: "x", ProviderOptions: map[string]interface{}{"assemblyai": none}})
	if got := s.calls[0].body["encoding"]; got != "mp3" {
		t.Fatalf("encoding = %v", got)
	}
}
