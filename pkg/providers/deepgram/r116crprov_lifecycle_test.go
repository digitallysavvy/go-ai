package deepgram

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Every exit event of the scripted peer and the caller (pkg/internal/wslifecycle),
// including a caller audio / text source that panics.
func r116crprovDgTranscription(modelID string) wslifecycle.Open {
	return func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		rate := 16000
		m := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: base}), modelID)
		r, err := m.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
}

func TestR116crprovDeepgramTranscriptionLifecycle(t *testing.T) {
	wslifecycle.Run(t, r116crprovDgTranscription("nova-3"), wslifecycle.Options{
		ErrorFrame: `{"type":"Error","description":"boom"}`,
		EventTypes: []string{"Error", "Metadata", "Results"},
	})
}

func TestR116crprovDeepgramFluxLifecycle(t *testing.T) {
	wslifecycle.Run(t, r116crprovDgTranscription("flux-general-en"), wslifecycle.Options{
		ErrorFrame: `{"type":"Error","description":"boom"}`,
		EventTypes: []string{"Error", "Connected", "TurnInfo"},
	})
}

func TestR116crprovDeepgramSpeechLifecycle(t *testing.T) {
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		m := NewSpeechModel(New(Config{APIKey: "k", BaseURL: base}), "flux")
		r, err := m.DoStreamSpeech(ctx, &provider.SpeechStreamOptions{Text: src.Text(), Voice: "haley"})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{
		Speech:     true,
		ErrorFrame: `{"type":"Error","description":"boom"}`,
		EventTypes: []string{"Error", "Connected", "SpeechMetadata", "SessionMetadata"},
	})
}
