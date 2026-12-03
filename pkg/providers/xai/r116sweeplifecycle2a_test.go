package xai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 lifecycle sweep, WebSocket streams: every exit event of the
// scripted peer and the caller (pkg/internal/wslifecycle).

func TestR116SweepLifecycle2aXAITranscription(t *testing.T) {
	rate := 16000
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		r, err := newTestXAITranscriptionModel(base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{Greeting: []string{`{"type":"transcript.created"}`}, ErrorFrame: `{"type":"error","message":"boom"}`, DoneFrame: `{"type":"transcript.done","text":"hi"}`, EventTypes: []string{"transcript.created", "transcript.partial", "transcript.done", "error"}})
}
