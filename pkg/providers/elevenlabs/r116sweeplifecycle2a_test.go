package elevenlabs

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 lifecycle sweep, WebSocket streams: every exit event of the
// scripted peer and the caller (pkg/internal/wslifecycle).

func TestR116SweepLifecycle2aTranscription(t *testing.T) {
	rate := 16000
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		m := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: base}), ModelScribeV2Realtime)
		r, err := m.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{Greeting: []string{`{"message_type":"session_started","session_id":"s"}`}, TypeKey: "message_type", EventTypes: []string{"session_started", "partial_transcript", "committed_transcript", "final_transcript", "committed_transcript_with_timestamps", "final_transcript_with_timestamps", "error", "scribe_error", "auth_error", "quota_exceeded", "input_error"}})
}

func TestR116SweepLifecycle2aSpeech(t *testing.T) {
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		r, err := newSpeechTestModel(t, base, "eleven_flash_v2_5").DoStreamSpeech(ctx, &provider.SpeechStreamOptions{Text: src.Text()})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{Speech: true, Frames: []string{`{"audio":"AAAA"}`, `{"audio":1}`, `{"isFinal":true}`, `{"error":"x"}`, `{"error":1}`, `{"message":"x"}`, `[]`, `1`, `null`}})
}
