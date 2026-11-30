package xai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A peer that stops reading (blocked audio write) or never speaks must not
// hold Close, a ctx abort or Next of the stream (round 111).
func TestR111wscloseXAITranscription(t *testing.T) {
	rate := 16000
	open := func(ctx context.Context, base string, audio provider.AudioStream) (wstest.Stream, error) {
		r, err := newTestXAITranscriptionModel(base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open, `{"type":"transcript.created"}`)
	wstest.SilentPeer(t, open, `{"type":"transcript.created"}`)
}
