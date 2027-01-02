package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should pass the original audio stream through when no telemetry integration is configured
func TestStreamTranscriptionPassesOriginalAudioWithoutIntegration(t *testing.T) {
	t.Parallel()
	audio := newMockChanAudioStream([]byte{1, 2, 3})
	var captured provider.AudioStream
	model := &mockTranscriptionStreamerModel{doStreamFn: func(_ context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		captured = opts.Audio
		return sliceStreamResult(
			provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeStreamStart},
			provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinish, FinishText: "Hello"},
		), nil
	}}
	// An empty per-call list: no integration, whatever is registered globally.
	result, err := StreamTranscription(context.Background(), StreamTranscriptionOptions{
		Model: model, Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"},
		Telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := result.Text(); err != nil {
		t.Fatal(err)
	}
	if captured != provider.AudioStream(audio) {
		t.Fatalf("the model got %T, want the caller's audio stream itself", captured)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should not interfere with a model-owned audio stream when the model stream errors mid-pipe
func TestStreamTranscriptionLeavesModelOwnedAudioAloneOnMidPipeError(t *testing.T) {
	t.Parallel()
	audio := newMockChanAudioStream([]byte{1, 2, 3})
	streamErr := errors.New("connection lost")
	model := &mockTranscriptionStreamerModel{doStreamFn: func(context.Context, *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		return &provider.TranscriptionStreamResult{Stream: &erroringTranscriptionStream{
			parts: []provider.TranscriptionStreamPart{{Type: provider.TranscriptionStreamPartTypeStreamStart}},
			err:   streamErr,
		}}, nil
	}}
	result, err := StreamTranscription(context.Background(), StreamTranscriptionOptions{Model: model, Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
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
	if _, err := result.Text(); !errors.Is(err, streamErr) {
		t.Fatalf("Text error = %v, want %v", err, streamErr)
	}
	if cancelled, reason := audio.wasCancelled(); cancelled {
		t.Fatalf("core cancelled the model-owned audio stream (reason %v)", reason)
	}
}
