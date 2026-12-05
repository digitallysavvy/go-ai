package elevenlabs

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A peer that stops reading (blocked write) or never speaks must not hold
// Close, a ctx abort or Next of the ElevenLabs streams (round 111).
func TestR111wscloseElevenLabsTranscription(t *testing.T) {
	rate := 16000
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		m := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: base}), ModelScribeV2Realtime)
		r, err := m.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open, `{"message_type":"session_started","session_id":"s"}`)
	wstest.SilentPeer(t, open, `{"message_type":"session_started","session_id":"s"}`)
}

func TestR111wscloseElevenLabsSpeech(t *testing.T) {
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		r, err := newSpeechTestModel(t, base, "eleven_flash_v2_5").DoStreamSpeech(ctx, &provider.SpeechStreamOptions{Text: src.Text})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open)
	wstest.SilentPeer(t, open)
}
