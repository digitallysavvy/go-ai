package ai

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

func codexDrainMediaParts[P any](stream interface{ Next() (*P, error) }) ([]P, error) {
	var all []P
	for {
		part, err := stream.Next()
		if err == io.EOF {
			return all, nil
		}
		if err != nil {
			return all, err
		}
		all = append(all, *part)
	}
}

func codexMediaAudioFormat() provider.AudioFormat {
	return provider.AudioFormat{Type: "audio/pcm", Rate: intPtrT(16000)}
}

func codexMediaStreamResponse() *provider.TranscriptionStreamResponseMetadata {
	return &provider.TranscriptionStreamResponseMetadata{Timestamp: codexSpeechDate, ModelID: "test-model-id", Headers: map[string]string{"x-test": "value"}}
}

func codexMediaTranscribeFixture(parts ...provider.TranscriptionStreamPart) *mockTranscriptionStreamerModel {
	return &mockTranscriptionStreamerModel{doStreamFn: func(context.Context, *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		r := sliceStreamResult(parts...)
		r.Response = codexMediaStreamResponse()
		return r, nil
	}}
}

func codexMediaTranscribeRun(t *testing.T, opts StreamTranscriptionOptions) *StreamTranscriptionResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	r, err := StreamTranscription(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func codexMediaTranscribeParts(t *testing.T, r *StreamTranscriptionResult) ([]TranscriptionStreamPart, error) {
	t.Helper()
	s, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	return codexDrainMediaParts(s)
}

func TestTSPortCodexMedia2StreamTranscribeEmpty(t *testing.T) {
	for _, tc := range []struct {
		name                                     string
		useFull, withWarnings, finish, errorPart bool
	}{
		// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should reject final promises when no transcript is returned
		{"Missing", true, false, true, false},
		// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should keep already-resolved promises resolved when the stream errors later
		{"KeepsWarnings", true, true, true, false},
		// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should reject the result promises without consuming fullStream when no transcript is produced
		{"EOFWithoutFull", false, false, false, false},
		// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > when the provider reports an error part > should attach the provider error as the cause when the stream finishes with an empty transcript
		{"CauseOnFinish", false, false, true, true},
		// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should not set a cause when the stream ends without a transcript or provider error
		{"EOFWithNoCause", false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			warnings := []types.Warning{}
			if tc.withWarnings {
				warnings = []types.Warning{{Type: "other", Message: "test warning"}}
			}
			parts := []provider.TranscriptionStreamPart{{Type: "stream-start", Warnings: warnings}}
			var cause error
			if tc.errorPart {
				cause = errors.New("provider quota exceeded")
				parts = append(parts, provider.TranscriptionStreamPart{Type: "error", Err: cause})
			}
			if tc.finish {
				finish := provider.TranscriptionStreamPart{Type: "finish", FinishText: "", Segments: []provider.TranscriptSegment{}}

				parts = append(parts, finish)
			}
			r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: codexMediaTranscribeFixture(parts...), Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat()})
			if tc.useFull {
				_, err := codexMediaTranscribeParts(t, r)
				if !IsNoTranscriptGeneratedError(err) || err.Error() != "No transcript generated." {
					t.Fatalf("stream error = %T %v", err, err)
				}
			}
			_, err := r.Text()
			var missing *NoTranscriptGeneratedError
			if !errors.As(err, &missing) || err.Error() != "No transcript generated." || missing.Cause != cause {
				t.Fatalf("result error = %T %#v, want NoTranscriptGeneratedError and cause %v", err, err, cause)
			}
			if tc.name == "Missing" && (len(missing.Responses) != 1 || missing.Responses[0].Timestamp != codexSpeechDate || missing.Responses[0].ModelID != "test-model-id") {
				t.Fatalf("missing-result response = %#v", missing)
			}
			if tc.withWarnings {
				got, err := r.Warnings()
				if err != nil || !reflect.DeepEqual(got, warnings) {
					t.Fatalf("warnings = %#v, error = %v", got, err)
				}
			}
		})
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > when the provider reports an error part > should resolve the transcript when the stream recovers after the error part
func TestTSPortCodexMedia2StreamTranscribeRecovers(t *testing.T) {
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: codexMediaTranscribeFixture(provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		provider.TranscriptionStreamPart{Type: "error", Err: errors.New("provider quota exceeded")}, provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello", Segments: []provider.TranscriptSegment{}}),
		Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat()})
	if got, err := r.Text(); err != nil || got != "Hello" {
		t.Fatalf("result = %q, error = %v", got, err)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should cancel the audio stream when doStream rejects
func TestTSPortCodexMedia2StreamTranscribeCancelsAudioOnSetupFailure(t *testing.T) {
	failure := errors.New("authentication failed")
	audio := &mockChanAudioStream{chunks: make(chan []byte)}
	model := &mockTranscriptionStreamerModel{doStreamFn: func(context.Context, *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		return nil, failure
	}}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: audio, InputAudioFormat: codexMediaAudioFormat()})
	_, streamErr := codexMediaTranscribeParts(t, r)
	_, finalErr := r.Text()
	cancelled, reason := audio.wasCancelled()
	if streamErr != failure || finalErr != failure || !cancelled || reason != failure {
		t.Fatalf("stream error = %v, result error = %v, input cancelled = %t with %v", streamErr, finalErr, cancelled, reason)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should abort a still-pending doStream when fullStream is cancelled
func TestTSPortCodexMedia2StreamTranscribeCancelsPendingSetup(t *testing.T) {
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	defer close(release)
	model := &mockTranscriptionStreamerModel{doStreamFn: func(_ context.Context, args *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		entered <- args.AbortSignal
		<-release
		return nil, errors.New("provider setup released")
	}}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: &mockChanAudioStream{chunks: make(chan []byte)}, InputAudioFormat: codexMediaAudioFormat()})
	stream, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case observed := <-entered:
		if !errors.Is(observed.Err(), context.Canceled) {
			t.Fatalf("provider signal error = %v", observed.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("provider setup did not start")
	}
}

func TestTSPortCodexMedia2StreamTranscribeOwnership(t *testing.T) {
	for _, tc := range []struct {
		name    string
		noParts bool
	}{
		// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should reject fullStream access after a result promise claimed the stream
		{"PromiseFirst", false},
		// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should support iterating fullStream before awaiting promises
		{"StreamFirst", false},
		// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should reject a second fullStream access
		{"SecondClaim", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := []provider.TranscriptionStreamPart{provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}}}
			if !tc.noParts {
				parts = append(parts, provider.TranscriptionStreamPart{Type: "transcript-delta", ID: "item-1", Delta: "Hello"})
			}
			parts = append(parts, provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello", Segments: []provider.TranscriptSegment{}})
			r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: codexMediaTranscribeFixture(parts...), Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat()})
			switch tc.name {
			case "PromiseFirst":
				if got, err := r.Text(); err != nil || got != "Hello" {
					t.Fatalf("result = %q, error = %v", got, err)
				}
				if _, err := r.FullStream(); err == nil || err.Error() != "fullStream cannot be accessed after a result promise." {
					t.Fatalf("second access = %v", err)
				}
			case "StreamFirst":
				got, err := codexMediaTranscribeParts(t, r)
				want := []TranscriptionStreamPart{{Type: "transcript-delta", ID: "item-1", Delta: "Hello"}}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("parts = %#v, error = %v", got, err)
				}
				if got, err := r.Text(); err != nil || got != "Hello" {
					t.Fatalf("result = %q, error = %v", got, err)
				}
			case "SecondClaim":
				stream, err := r.FullStream()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := r.FullStream(); err == nil || err.Error() != "fullStream can only be accessed once." {
					t.Fatalf("second access = %v", err)
				}
				if err := stream.Close(); err != nil {
					t.Fatal(err)
				}
				if _, err := r.Text(); err == nil {
					t.Fatal("result resolved after cancellation")
				}
			}
		})
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should resolve a result promise while fullStream is actively consumed
func TestTSPortCodexMedia2StreamTranscribeActiveConsumption(t *testing.T) {
	model := &mockTranscriptionStreamerModel{doStreamFn: nil}
	ch := make(chan provider.TranscriptionStreamPart, 3)
	model.doStreamFn = func(ctx context.Context, _ *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		return &provider.TranscriptionStreamResult{Stream: &liveProviderTranscriptionStream{ctx: ctx, parts: ch}}, nil
	}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat()})
	s, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ch <- provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}}
	ch <- provider.TranscriptionStreamPart{Type: "transcript-delta", ID: "item-1", Delta: "Hello"}
	got, err := s.Next()
	want := &TranscriptionStreamPart{Type: "transcript-delta", ID: "item-1", Delta: "Hello"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("first part = %#v, error = %v", got, err)
	}
	readDone, resultDone := make(chan error, 1), make(chan error, 1)
	go func() {
		if got, err := s.Next(); err != io.EOF || got != nil {
			readDone <- errors.New("stream did not return clean EOF")
			return
		}
		readDone <- nil
	}()
	go func() {
		got, err := r.Text()
		if err == nil && got != "Hello" {
			err = errors.New("unexpected final text")
		}
		resultDone <- err
	}()
	ch <- provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello", Segments: []provider.TranscriptSegment{}}
	close(ch)
	for _, done := range []<-chan error{readDone, resultDone} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("pending stream read or result did not settle")
		}
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should send args to doStream
func TestTSPortCodexMedia2StreamTranscribeArgs(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var got *provider.TranscriptionStreamOptions
	model := &mockTranscriptionStreamerModel{doStreamFn: func(_ context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		got = opts
		return sliceStreamResult(provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
			provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello world", Segments: []provider.TranscriptSegment{}}), nil
	}}
	pm := map[string]interface{}{"mock": map[string]interface{}{"option": "value"}}
	r, err := StreamTranscription(ctx, StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: codexMediaAudioFormat(), ProviderOptions: pm, Headers: map[string]string{"custom-request-header": "request-header-value"},
		IncludeRawChunks: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := codexMediaTranscribeParts(t, r); err != nil {
		t.Fatal(err)
	}
	want := &provider.TranscriptionStreamOptions{Audio: got.Audio, AbortSignal: got.AbortSignal,
		InputAudioFormat: codexMediaAudioFormat(), ProviderOptions: pm, IncludeRawChunks: true,
		Headers: map[string]string{"custom-request-header": "request-header-value", "user-agent": "ai/" + sdkversion.Version}}
	if got.Audio == nil || got.AbortSignal == nil || got.AbortSignal.Err() != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("opts = %#v, want %#v with live signal", got, want)
	}
	cancel()
	if !errors.Is(got.AbortSignal.Err(), context.Canceled) {
		t.Fatalf("signal error = %v", got.AbortSignal.Err())
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should pass the original audio stream through when telemetry is disabled
func TestTSPortCodexMedia2StreamTranscribeAudioIdentity(t *testing.T) {
	audio := newMockChanAudioStream([]byte{1, 2, 3})
	var got provider.AudioStream
	model := &mockTranscriptionStreamerModel{doStreamFn: func(_ context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		got = opts.Audio
		return sliceStreamResult(provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
			provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello", Segments: []provider.TranscriptSegment{}}), nil
	}}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: audio, InputAudioFormat: codexMediaAudioFormat(), Telemetry: &TelemetrySettings{IsEnabled: new(bool)}})
	_, err := codexMediaTranscribeParts(t, r)
	if err != nil || got != audio {
		t.Fatalf("audio = %T, same input = %t, error = %v", got, got == audio, err)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should stream transcript parts and resolve final metadata
func TestTSPortCodexMedia2StreamTranscribeMetadata(t *testing.T) {
	t.Setenv("AI_SDK_LOG_WARNINGS", "")
	logs := core23LogWarnings(t)
	warnings := []types.Warning{{Type: "other", Message: "test warning"}}
	pm := map[string]interface{}{"mock": map[string]interface{}{"key": "value"}}
	duration := 1.0
	m := codexMediaTranscribeFixture(
		provider.TranscriptionStreamPart{Type: "stream-start", Warnings: warnings},
		provider.TranscriptionStreamPart{Type: "transcript-delta", ID: "item-1", Delta: "Hel"},
		provider.TranscriptionStreamPart{Type: "transcript-delta", ID: "item-1", Delta: "lo"},
		provider.TranscriptionStreamPart{Type: "transcript-final", ID: "item-1", Text: "Hello"},
		provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello", Segments: []provider.TranscriptSegment{{Text: "Hello", StartSecond: 0, EndSecond: 1}},
			Language: "en", DurationInSeconds: &duration, ProviderMetadata: pm})
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: m, Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat()})
	parts, err := codexMediaTranscribeParts(t, r)
	wantParts := []TranscriptionStreamPart{{Type: "transcript-delta", ID: "item-1", Delta: "Hel"},
		{Type: "transcript-delta", ID: "item-1", Delta: "lo"}, {Type: "transcript-final", ID: "item-1", Text: "Hello"}}
	if err != nil || !reflect.DeepEqual(parts, wantParts) {
		t.Fatalf("parts = %#v, error = %v", parts, err)
	}
	if got, err := r.Text(); err != nil || got != "Hello" {
		t.Fatalf("text = %q, %v", got, err)
	}
	if got, err := r.Segments(); err != nil || !reflect.DeepEqual(got, []TranscriptionSegment{{Text: "Hello", StartSecond: 0, EndSecond: 1}}) {
		t.Fatalf("segments = %#v, %v", got, err)
	}
	if got, err := r.Language(); err != nil || got != "en" {
		t.Fatalf("language = %q, %v", got, err)
	}
	if got, err := r.DurationInSeconds(); err != nil || got == nil || *got != 1 {
		t.Fatalf("duration = %v, %v", got, err)
	}
	if got, err := r.Warnings(); err != nil || !reflect.DeepEqual(got, warnings) {
		t.Fatalf("warnings = %#v, %v", got, err)
	}
	wantResponses := []TranscriptionModelResponseMetadata{{Timestamp: codexSpeechDate, ModelID: "test-model-id", Headers: map[string]string{"x-test": "value"}}}
	if got, err := r.Responses(); err != nil || !reflect.DeepEqual(got, wantResponses) {
		t.Fatalf("responses = %#v, %v", got, err)
	}
	if got, err := r.ProviderMetadata(); err != nil || !reflect.DeepEqual(got, pm) {
		t.Fatalf("provider metadata = %#v, %v", got, err)
	}
	wantLog := []LogWarningsOptions{{Warnings: warnings, Provider: "mock-provider", Model: "mock-model-id"}}
	if got := logs(); !reflect.DeepEqual(got, wantLog) {
		t.Fatalf("logs = %#v, want %#v", got, wantLog)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should throw UnsupportedFunctionalityError when doStream is unavailable
func TestTSPortCodexMedia2StreamTranscribeUnsupported(t *testing.T) {
	_, err := StreamTranscription(t.Context(), StreamTranscriptionOptions{Model: &mockTranscriptionModelNoStream{},
		Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat()})
	if !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("error = %T %v", err, err)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should emit one correlated telemetry error for a provider stream failure
func TestTSPortCodexMedia2StreamTranscribeFailureTelemetry(t *testing.T) {
	cause := errors.New("connection lost")
	rec := &r94streamTranscribeAllEvents{}
	model := &mockTranscriptionStreamerModel{doStreamFn: func(context.Context, *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		return &provider.TranscriptionStreamResult{Stream: &erroringTranscriptionStream{err: cause}, Response: codexMediaStreamResponse()}, nil
	}}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: codexMediaAudioFormat(), Telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{rec}}})
	if _, err := codexMediaTranscribeParts(t, r); err != cause {
		t.Fatalf("error = %v, want original provider error", err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.starts) != 1 || len(rec.ends) != 0 || len(rec.errs) != 1 || rec.starts[0].CallID == "" ||
		rec.errs[0].CallID != rec.starts[0].CallID || rec.errs[0].Error != cause || rec.errs[0].AIVersion != sdkversion.Version {
		t.Fatalf("telemetry starts = %#v, ends = %#v, errors = %#v", rec.starts, rec.ends, rec.errs)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should cancel the model stream when fullStream is cancelled early
func TestTSPortCodexMedia2StreamTranscribeEarlyClose(t *testing.T) {
	providerClosed := make(chan struct{})
	rec := &r94streamTranscribeAllEvents{}
	ch := make(chan provider.TranscriptionStreamPart, 3)
	ch <- provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}}
	ch <- provider.TranscriptionStreamPart{Type: "transcript-delta", ID: "item-1", Delta: "Hel"}
	ch <- provider.TranscriptionStreamPart{Type: "transcript-delta", ID: "item-1", Delta: "lo"}
	model := &mockTranscriptionStreamerModel{doStreamFn: func(ctx context.Context, _ *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		return &provider.TranscriptionStreamResult{Stream: &liveProviderTranscriptionStream{ctx: ctx, parts: ch, onClose: func() { close(providerClosed) }}, Response: codexMediaStreamResponse()}, nil
	}}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat(),
		Telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{rec}}})
	stream, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	part, err := stream.Next()
	if err != nil || part.Type != "transcript-delta" {
		t.Fatalf("part = %#v, error = %v", part, err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Text(); err == nil {
		t.Fatal("cancelled transcript resolved")
	}
	select {
	case <-providerClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("provider stream was not closed")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.starts) != 1 || len(rec.ends) != 0 || len(rec.errs) != 1 || rec.errs[0].CallID != rec.starts[0].CallID ||
		rec.errs[0].Error == nil || rec.errs[0].AIVersion != sdkversion.Version {
		t.Fatalf("telemetry starts = %#v, ends = %#v, errors = %#v", rec.starts, rec.ends, rec.errs)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should resolve the result promises without consuming fullStream
func TestTSPortCodexMedia2StreamTranscribeImplicitConsumption(t *testing.T) {
	duration := 1.0
	model := codexMediaTranscribeFixture(
		provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		provider.TranscriptionStreamPart{Type: "transcript-delta", ID: "item-1", Delta: "Hello"},
		provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello", Segments: []provider.TranscriptSegment{{Text: "Hello", EndSecond: 1}},
			Language: "en", DurationInSeconds: &duration})
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat()})
	if got, err := r.Text(); err != nil || got != "Hello" {
		t.Fatalf("text = %q, %v", got, err)
	}
	if got, err := r.Segments(); err != nil || !reflect.DeepEqual(got, []TranscriptionSegment{{Text: "Hello", StartSecond: 0, EndSecond: 1}}) {
		t.Fatalf("segments = %#v, %v", got, err)
	}
	if got, err := r.Warnings(); err != nil || !reflect.DeepEqual(got, []types.Warning{}) {
		t.Fatalf("warnings = %#v, %v", got, err)
	}
}

// TS: packages/ai/src/transcribe/stream-transcribe.test.ts :: streamTranscription > should emit telemetry events with the consumed audio byte count
func TestTSPortCodexMedia2StreamTranscribeConsumedAudio(t *testing.T) {
	pm := map[string]interface{}{"mock": map[string]interface{}{"traceId": "trace-1"}}
	usage := map[string]interface{}{"inputTokens": 3}
	model := &mockTranscriptionStreamerModel{doStreamFn: func(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		for {
			_, err := opts.Audio.Next(ctx)
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
		}
		return sliceStreamResult(provider.TranscriptionStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
			provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello", Segments: []provider.TranscriptSegment{}, ProviderMetadata: pm, Usage: usage}), nil
	}}
	rec := &r94streamTranscribeAllEvents{}
	r := codexMediaTranscribeRun(t, StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}, []byte{4, 5}),
		InputAudioFormat: codexMediaAudioFormat(), Telemetry: &TelemetrySettings{FunctionID: "stream-audio", Integrations: []telemetry.TelemetryIntegration{rec}}})
	if _, err := codexMediaTranscribeParts(t, r); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.starts) != 1 || len(rec.ends) != 1 {
		t.Fatalf("start = %#v, end = %#v", rec.starts, rec.ends)
	}
	st, en := rec.starts[0], rec.ends[0]
	if st.CallID == "" || st.CallID != en.CallID || st.OperationType != "ai.streamTranscribe" || en.OperationType != "ai.streamTranscribe" ||
		st.AudioByteLength != nil || st.AudioMediaType != "audio/pcm" || en.AudioByteLength == nil || *en.AudioByteLength != 5 ||
		en.AudioMediaType != "audio/pcm" || en.Text != "Hello" || !reflect.DeepEqual(en.ProviderUsage, usage) ||
		!reflect.DeepEqual(en.ProviderMetadata, pm) || st.Settings.FunctionID != "stream-audio" || en.Settings.FunctionID != "stream-audio" {
		t.Fatalf("start = %#v; end = %#v", st, en)
	}
}
