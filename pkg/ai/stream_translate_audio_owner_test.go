package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should not interfere with a model-owned audio stream when the model stream errors mid-pipe
func TestStreamSpeechTranslationLeavesModelOwnedAudioAloneOnMidPipeError(t *testing.T) {
	t.Parallel()
	audio := newMockChanAudioStream([]byte{1, 2, 3})
	streamErr := errors.New("connection lost")
	model := &mockSpeechTranslationModel{doStreamFn: func(context.Context, *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		return &provider.SpeechTranslationStreamResult{Stream: &erroringTranslationStream{
			parts: []provider.SpeechTranslationStreamPart{{Type: provider.SpeechTranslationStreamPartTypeStreamStart}},
			err:   streamErr,
		}}, nil
	}}
	result, err := StreamSpeechTranslation(context.Background(), StreamSpeechTranslationOptions{Model: model, Audio: audio, TargetLanguage: "es"})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := result.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := stream.Next(); err != nil {
			if !errors.Is(err, streamErr) {
				t.Fatalf("stream error = %v, want %v", err, streamErr)
			}
			break
		}
	}
	if _, err := result.TranslationText(); !errors.Is(err, streamErr) {
		t.Fatalf("TranslationText error = %v, want %v", err, streamErr)
	}
	if cancelled, reason := audio.wasCancelled(); cancelled {
		t.Fatalf("core cancelled the model-owned audio stream (reason %v)", reason)
	}
}

// abortErroringTranslationStream yields its parts, then fails with its own
// error once ctx ends, as providers error their stream on abort.
type abortErroringTranslationStream struct {
	ctx   context.Context
	parts chan provider.SpeechTranslationStreamPart
}

func (s *abortErroringTranslationStream) Next() (*provider.SpeechTranslationStreamPart, error) {
	select {
	case p := <-s.parts:
		return &p, nil
	case <-s.ctx.Done():
		return nil, errors.New("translation aborted")
	}
}
func (s *abortErroringTranslationStream) Err() error   { return nil }
func (s *abortErroringTranslationStream) Close() error { return nil }

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should error the stream when the external abort signal fires mid-stream
func TestStreamSpeechTranslationSurfacesProviderErrorOnExternalAbort(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	parts := make(chan provider.SpeechTranslationStreamPart, 2)
	parts <- provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeStreamStart}
	parts <- provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeOutputTextDelta, ID: "item-1", Delta: "Ho"}
	model := &mockSpeechTranslationModel{doStreamFn: func(ctx context.Context, _ *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		return &provider.SpeechTranslationStreamResult{Stream: &abortErroringTranslationStream{ctx: ctx, parts: parts}}, nil
	}}
	result, err := StreamSpeechTranslation(ctx, StreamSpeechTranslationOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}), TargetLanguage: "es"})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := result.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	part, err := stream.Next()
	if err != nil || part.Type != provider.SpeechTranslationStreamPartTypeOutputTextDelta || part.Delta != "Ho" {
		t.Fatalf("first part = %+v, %v", part, err)
	}
	cancel()
	if _, err := stream.Next(); err == nil || err.Error() != "translation aborted" {
		t.Fatalf("stream error after abort = %v, want the provider's \"translation aborted\"", err)
	}
	if _, err := result.TranslationText(); err == nil || err.Error() != "translation aborted" {
		t.Fatalf("TranslationText error = %v, want the provider's \"translation aborted\"", err)
	}
}
