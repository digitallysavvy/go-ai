package openai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A peer that stops reading (blocked audio write) or never speaks must not
// hold Close, a ctx abort or Next of the realtime streams (round 111).
func TestR111wscloseOpenAITranscription(t *testing.T) {
	open := func(ctx context.Context, base string, audio provider.AudioStream) (wstest.Stream, error) {
		r, err := newTestTranscriptionModel(base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open)
	wstest.SilentPeer(t, open)
}

func TestR111wscloseOpenAISpeechTranslation(t *testing.T) {
	rate := 24000
	open := func(ctx context.Context, base string, audio provider.AudioStream) (wstest.Stream, error) {
		r, err := newTestSpeechTranslationModel(base).DoStream(ctx, &provider.SpeechTranslationStreamOptions{Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, TargetLanguage: "es"})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open)
	wstest.SilentPeer(t, open)
}
