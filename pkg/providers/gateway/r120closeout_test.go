package gateway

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
func TestR120closeoutGatewaySourceCancelFaults(t *testing.T) {
	rate := 16000
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		r, err := newTestGatewayTranscriptionModel(t, base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.CancelFaults(t, open)
}

func TestR120closeoutGatewaySpeechSourceCancelFaults(t *testing.T) {
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		r, err := newTestGatewaySpeechModel(t, base).DoStreamSpeech(ctx, &provider.SpeechStreamOptions{Text: src.Text})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.CancelFaults(t, open)
}
