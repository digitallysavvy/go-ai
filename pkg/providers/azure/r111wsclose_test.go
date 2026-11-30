package azure

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A peer that stops reading (blocked audio write) or never speaks must not
// hold Close, a ctx abort or Next of the MAI realtime stream (round 111).
func TestR111wscloseAzureMaiTranscription(t *testing.T) {
	rate := 16000
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		p, err := New(Config{APIKey: "k", ResourceName: "r", MaiBaseURL: base})
		if err != nil {
			return wstest.Stream{}, err
		}
		model, err := p.TranscriptionModel("mai-transcribe-2-streaming")
		if err != nil {
			return wstest.Stream{}, err
		}
		r, err := model.(provider.TranscriptionStreamer).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open, `{"type":"session.created"}`, `{"type":"session.updated"}`)
	wstest.SilentPeer(t, open, `{"type":"session.created"}`, `{"type":"session.updated"}`)
}
