package gateway

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 lifecycle sweep, WebSocket streams: every exit event of the
// scripted peer and the caller (pkg/internal/wslifecycle).

func TestR116SweepLifecycle2aGatewayTranscription(t *testing.T) {
	rate := 16000
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		r, err := newTestGatewayTranscriptionModel(t, base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{Frames: []string{`{"type":"error"}`, `{"type":"error","error":1}`, `{"type":"transcript"}`, `{"type":"finish"}`, `[]`, `1`}})
}

func TestR116SweepLifecycle2aGatewaySpeech(t *testing.T) {
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		r, err := newTestGatewaySpeechModel(t, base).DoStreamSpeech(ctx, &provider.SpeechStreamOptions{Text: src.Text()})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{Speech: true, Frames: []string{`{"type":"error"}`, `{"type":"audio"}`, `{"type":"finish"}`, `[]`, `1`}})
}
