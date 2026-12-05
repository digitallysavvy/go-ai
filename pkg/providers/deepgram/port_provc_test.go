package deepgram

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS c2ef7138f8 catalog refactor (ruling 13): the voice-family and streaming
// predicates moved into the catalog; unknown IDs must behave as before.
func TestPortProvcVoiceFamilyPredicateOnUnknownIDs(t *testing.T) {
	for id, want := range map[string]bool{
		"aura": true, "aura-2": true, "flux": true,
		"aura-2-thalia-en": false, "flux-haley-en": false, "aura-3": false, "future-voice": false, "": false,
	} {
		if got := isSpeechVoiceFamilyID(id); got != want {
			t.Errorf("voice family %q = %v, want %v", id, got, want)
		}
	}
}

func TestPortProvcStreamingPredicateOnUnknownIDs(t *testing.T) {
	// TS 743e15b5f5: no model ID is rejected as non-streaming any more; a
	// flux* ID takes the Flux path and every other ID the Nova path, and both
	// fail on the missing audio format before any connection.
	for id, flux := range map[string]bool{"flux-general-en": true, "flux": true, "future-model": false, "nova-3": false, "my-flux": false} {
		m := NewTranscriptionModel(New(Config{APIKey: "k"}), id)
		_, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{})
		var unsupported *providererrors.UnsupportedFunctionalityError
		if errors.As(err, &unsupported) {
			t.Errorf("DoStream(%q) is rejected as unsupported (flux=%v): %v", id, flux, err)
		}
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Field != "inputAudioFormat" {
			t.Errorf("DoStream(%q) err = %v, want the inputAudioFormat error", id, err)
		}
		if got := isFluxTranscriptionModelID(id); got != flux {
			t.Errorf("isFluxTranscriptionModelID(%q) = %v, want %v", id, got, flux)
		}
	}
}
