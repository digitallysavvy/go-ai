package azure

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 lifecycle sweep, WebSocket streams: every exit event of the
// scripted peer and the caller (pkg/internal/wslifecycle).

func TestR116SweepLifecycle2aAzureMaiTranscription(t *testing.T) {
	rate := 16000
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		p, err := New(Config{APIKey: "k", ResourceName: "r", MaiBaseURL: base})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		model, err := p.TranscriptionModel("mai-transcribe-2-streaming")
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		r, err := model.(provider.TranscriptionStreamer).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{Greeting: []string{`{"type":"session.created"}`, `{"type":"session.updated"}`}, ErrorFrame: `{"type":"error","error":{"message":"boom"}}`, EventTypes: []string{"session.created", "session.updated", "conversation.item.input_audio_transcription.delta", "conversation.item.input_audio_transcription.intermediate", "conversation.item.input_audio_transcription.completed", "conversation.item.input_audio_transcription.failed", "error"}})
}
