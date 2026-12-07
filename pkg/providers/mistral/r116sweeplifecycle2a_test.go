package mistral

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 lifecycle sweep, WebSocket streams: every exit event of the
// scripted peer and the caller (pkg/internal/wslifecycle).

func TestR116SweepLifecycle2aMistralTranscription(t *testing.T) {
	rate := 16000
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		m := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: base + "/v1"}), ModelVoxtralMiniTranscribeRealtime3)
		r, err := m.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{Greeting: []string{`{"type":"session.created"}`, `{"type":"session.updated"}`}, ErrorFrame: `{"type":"error","error":{"message":"boom"}}`, DoneFrame: `{"type":"transcription.done","text":"hi"}`, EventTypes: []string{"session.created", "session.updated", "transcription.text.delta", "transcription.segment", "transcription.done", "error"}})
}
