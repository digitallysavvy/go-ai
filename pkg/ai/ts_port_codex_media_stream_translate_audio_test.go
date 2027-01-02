package ai

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Second port of the TS case packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should not interfere with a model-owned audio stream when the model stream errors mid-pipe
// (its directive is on TestStreamSpeechTranslationLeavesModelOwnedAudioAloneOnMidPipeError, core-14).
func TestTSPortCodexMedia2StreamTranslateModelOwnedAudio(t *testing.T) {
	failure := errors.New("connection lost")
	audio := newMockChanAudioStream([]byte{1, 2, 3})
	var read []byte
	model := &mockSpeechTranslationModel{doStreamFn: func(ctx context.Context, opts *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		var err error
		read, err = opts.Audio.Next(ctx)
		if err != nil {
			return nil, err
		}
		return &provider.SpeechTranslationStreamResult{Stream: &erroringTranslationStream{err: failure}, Response: codexMediaStreamResponse()}, nil
	}}
	r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: model, Audio: audio, InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	_, pipeErr := codexMediaTranslateParts(t, r)
	_, resultErr := r.TranslationText()
	cancelled, _ := audio.wasCancelled()
	if pipeErr != failure || resultErr != failure || !reflect.DeepEqual(read, []byte{1, 2, 3}) || cancelled {
		t.Fatalf("provider read = %v, pipe error = %v, result error = %v, input cancelled = %t", read, pipeErr, resultErr, cancelled)
	}
}

type codexTranslationAbortStream struct {
	*liveProviderTranslationStream
	cause error
}

func (s codexTranslationAbortStream) Next() (*provider.SpeechTranslationStreamPart, error) {
	part, err := s.liveProviderTranslationStream.Next()
	if errors.Is(err, context.Canceled) {
		return nil, s.cause
	}
	return part, err
}

// Second port of the TS case packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should error the stream when the external abort signal fires mid-stream
// (its directive is on TestStreamSpeechTranslationSurfacesProviderErrorOnExternalAbort, core-14).
func TestTSPortCodexMedia2StreamTranslateExternalAbort(t *testing.T) {
	ctx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
	defer timeout()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	failure := errors.New("translation aborted")
	ch := make(chan provider.SpeechTranslationStreamPart, 2)
	ch <- provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}}
	ch <- provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Ho"}
	m := &mockSpeechTranslationModel{doStreamFn: func(ctx context.Context, _ *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		stream := codexTranslationAbortStream{liveProviderTranslationStream: &liveProviderTranslationStream{ctx: ctx, parts: ch}, cause: failure}
		return &provider.SpeechTranslationStreamResult{Stream: stream, Response: codexMediaStreamResponse()}, nil
	}}
	r, err := StreamSpeechTranslation(ctx, StreamSpeechTranslationOptions{Model: m, Audio: newMockChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	want := &SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Ho"}
	if got, err := stream.Next(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("part = %#v, error = %v", got, err)
	}
	cancel()
	_, readErr := stream.Next()
	_, resultErr := r.TranslationText()
	if readErr != failure || resultErr != failure {
		t.Fatalf("read error = %v, result error = %v, want provider abort error", readErr, resultErr)
	}
}
