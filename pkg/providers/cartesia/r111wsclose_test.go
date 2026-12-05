package cartesia

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A peer that stops reading (blocked audio write) or never speaks must not
// hold Close, a ctx abort or Next of the stream (round 111).
func TestR111wscloseCartesiaTranscription(t *testing.T) {
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		r, err := newCartesiaRealtimeTestModel(base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: rate(16000)}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open)
	wstest.SilentPeer(t, open)
}
