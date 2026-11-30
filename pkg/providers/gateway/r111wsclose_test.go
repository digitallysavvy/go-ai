package gateway

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A peer that stops reading (blocked write) or never speaks must not hold
// Close, a ctx abort or Next of the gateway streams (round 111).
func TestR111wscloseGatewayTranscription(t *testing.T) {
	rate := 16000
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		r, err := newTestGatewayTranscriptionModel(t, base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open)
	wstest.SilentPeer(t, open)
}

func TestR111wscloseGatewaySpeech(t *testing.T) {
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		r, err := newTestGatewaySpeechModel(t, base).DoStreamSpeech(ctx, &provider.SpeechStreamOptions{Text: src.Text})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open)
	wstest.SilentPeer(t, open)
}
