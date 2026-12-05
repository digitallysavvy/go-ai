package openai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 lifecycle sweep, WebSocket streams: every exit event of the
// scripted peer and the caller, over the OpenAI realtime streams.
func TestR116SweepLifecycle2aOpenAITranscription(t *testing.T) {
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		r, err := newTestTranscriptionModel(base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{EventTypes: []string{"conversation.item.input_audio_transcription.delta", "conversation.item.input_audio_transcription.completed", "error"}, ErrorFrame: `{"type":"error","error":{"message":"boom"}}`, DoneFrame: `{"type":"conversation.item.input_audio_transcription.completed","item_id":"i","transcript":"hi"}`})
}

func TestR116SweepLifecycle2aOpenAISpeechTranslation(t *testing.T) {
	rate := 24000
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		r, err := newTestSpeechTranslationModel(base).DoStream(ctx, &provider.SpeechTranslationStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, TargetLanguage: "es"})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{EventTypes: []string{"session.output_audio.delta", "session.output_transcript.delta", "session.input_transcript.delta", "session.closed", "error"}, DoneFrame: `{"type":"session.closed"}`})
}
