//go:build tsportred

package ai

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should pass the original audio stream through when no telemetry integration is configured
func TestTSPortCodexMedia2StreamTranscribeREDNoIntegration(t *testing.T) {
	audio := newMockChanAudioStream([]byte{1, 2, 3})
	var got provider.AudioStream
	model := &mockTranscriptionStreamerModel{doStreamFn: func(_ context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		got = opts.Audio
		return sliceStreamResult(provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
			provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello", Segments: []provider.TranscriptSegment{}}), nil
	}}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: audio, InputAudioFormat: codexMediaAudioFormat()})
	if _, err := codexMediaTranscribeParts(t, r); err != nil {
		t.Fatal(err)
	}
	if got != audio {
		t.Fatalf("provider audio = %T, want original %T", got, audio)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should not interfere with a model-owned audio stream when the model stream errors mid-pipe
func TestTSPortCodexMedia2StreamTranscribeREDModelOwnedAudio(t *testing.T) {
	failure := errors.New("connection lost")
	audio := newMockChanAudioStream([]byte{1, 2, 3})
	var read []byte
	model := &mockTranscriptionStreamerModel{doStreamFn: func(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		var err error
		read, err = opts.Audio.Next(ctx)
		if err != nil {
			return nil, err
		}
		return &provider.TranscriptionStreamResult{Stream: &erroringTranscriptionStream{err: failure}, Response: codexMediaStreamResponse()}, nil
	}}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: audio, InputAudioFormat: codexMediaAudioFormat()})
	_, pipeErr := codexMediaTranscribeParts(t, r)
	_, resultErr := r.Text()
	cancelled, _ := audio.wasCancelled()
	if pipeErr != failure || resultErr != failure || !reflect.DeepEqual(read, []byte{1, 2, 3}) || cancelled {
		t.Fatalf("provider read = %v, pipe error = %v, result error = %v, input cancelled = %t", read, pipeErr, resultErr, cancelled)
	}
}
