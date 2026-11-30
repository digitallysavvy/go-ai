package google

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A peer that stops reading (blocked audio write) or never speaks must not
// hold Close, a ctx abort or Next of the Live streams (round 111).
func TestR111wscloseGoogleTranscription(t *testing.T) {
	rate := 16000
	open := func(ctx context.Context, base string, audio provider.AudioStream) (wstest.Stream, error) {
		r, err := newLiveTestModel(t, base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open, `{"setupComplete":{}}`)
	wstest.SilentPeer(t, open, `{"setupComplete":{}}`)
}

func TestR111wscloseGoogleSpeechTranslation(t *testing.T) {
	rate := 16000
	open := func(ctx context.Context, base string, audio provider.AudioStream) (wstest.Stream, error) {
		r, err := newSpeechTranslationTestModel(t, base, 0).DoStream(ctx, &provider.SpeechTranslationStreamOptions{Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, TargetLanguage: "es"})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open, `{"setupComplete":{}}`)
	wstest.SilentPeer(t, open, `{"setupComplete":{}}`)
}
