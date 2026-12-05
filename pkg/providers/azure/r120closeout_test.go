package azure

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// Round 120 closeout: the run of the stream does not defer the caller source's
// Cancel; the session guard's done calls it once, isolated, after the run's
// fault is recorded. A Cancel that panics (any value) or ends the goroutine
// neither keeps Next, Close or the abort waiting nor leaves a goroutine.
func TestR120closeoutAzureSourceCancelFaults(t *testing.T) {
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
	wstest.CancelFaults(t, open, `{"type":"session.created"}`, `{"type":"session.updated"}`)
}
