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
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func codexMediaTranslateFixture(parts ...provider.SpeechTranslationStreamPart) *mockSpeechTranslationModel {
	return &mockSpeechTranslationModel{doStreamFn: func(context.Context, *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		r := translationSliceResult(parts...)
		r.Response = codexMediaStreamResponse()
		return r, nil
	}}
}

func codexMediaTranslateRun(t *testing.T, opts StreamSpeechTranslationOptions) *StreamSpeechTranslationResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	r, err := StreamSpeechTranslation(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func codexMediaTranslateParts(t *testing.T, r *StreamSpeechTranslationResult) ([]SpeechTranslationStreamPart, error) {
	t.Helper()
	s, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	return codexDrainMediaParts(s)
}

func TestTSPortCodexMedia2StreamTranslateEmpty(t *testing.T) {
	for _, tc := range []struct {
		name                                     string
		useFull, withWarnings, finish, errorPart bool
	}{
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should reject final promises when no translation is returned
		{"Missing", true, false, true, false},
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should keep already-resolved promises resolved when the stream errors later
		{"KeepsWarnings", true, true, true, false},
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should reject the result promises without consuming fullStream when no translation is produced
		{"EOFWithoutFull", false, false, false, false},

		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should not set a cause when the stream ends without a translation or provider error
		{"EOFWithNoCause", false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			warnings := []types.Warning{}
			if tc.withWarnings {
				warnings = []types.Warning{{Type: "other", Message: "test warning"}}
			}
			parts := []provider.SpeechTranslationStreamPart{{Type: "stream-start", Warnings: warnings}}
			var cause error
			if tc.errorPart {
				cause = errors.New("provider quota exceeded")
				parts = append(parts, provider.SpeechTranslationStreamPart{Type: "error", Err: cause})
			}
			if tc.finish {
				finish := provider.SpeechTranslationStreamPart{Type: "finish", OutputText: "", SourceText: "Hello"}
				if tc.withWarnings {
					finish.SourceText = ""
				}
				parts = append(parts, finish)
			}
			r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: codexMediaTranslateFixture(parts...), Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
			if tc.useFull {
				_, err := codexMediaTranslateParts(t, r)
				if !IsNoTranslationGeneratedError(err) || err.Error() != "No translation generated." {
					t.Fatalf("stream error = %T %v", err, err)
				}
			}
			_, err := r.TranslationText()
			var missing *NoTranslationGeneratedError
			if !errors.As(err, &missing) || err.Error() != "No translation generated." || missing.Cause != cause {
				t.Fatalf("result error = %T %#v, want NoTranslationGeneratedError and cause %v", err, err, cause)
			}
			if tc.name == "Missing" && (missing.Response.Timestamp != codexSpeechDate || missing.Response.ModelID != "test-model-id") {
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

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > when the provider reports an error part > should resolve the translation when the stream recovers after the error part
func TestTSPortCodexMedia2StreamTranslateRecovers(t *testing.T) {
	r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: codexMediaTranslateFixture(provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		provider.SpeechTranslationStreamPart{Type: "error", Err: errors.New("provider quota exceeded")}, provider.SpeechTranslationStreamPart{Type: "finish", OutputText: "Hola", SourceText: "Hello"}),
		Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	if got, err := r.TranslationText(); err != nil || got != "Hola" {
		t.Fatalf("result = %q, error = %v", got, err)
	}
}

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should cancel the audio stream when doStream rejects
func TestTSPortCodexMedia2StreamTranslateCancelsAudioOnSetupFailure(t *testing.T) {
	failure := errors.New("authentication failed")
	audio := &mockChanAudioStream{chunks: make(chan []byte)}
	model := &mockSpeechTranslationModel{doStreamFn: func(context.Context, *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		return nil, failure
	}}
	r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: model, Audio: audio, InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	_, streamErr := codexMediaTranslateParts(t, r)
	_, finalErr := r.TranslationText()
	cancelled, reason := audio.wasCancelled()
	if streamErr != failure || finalErr != failure || !cancelled || reason != failure {
		t.Fatalf("stream error = %v, result error = %v, input cancelled = %t with %v", streamErr, finalErr, cancelled, reason)
	}
}

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should abort a still-pending doStream when fullStream is cancelled
func TestTSPortCodexMedia2StreamTranslateCancelsPendingSetup(t *testing.T) {
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	defer close(release)
	model := &mockSpeechTranslationModel{doStreamFn: func(_ context.Context, args *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		entered <- args.AbortSignal
		<-release
		return nil, errors.New("provider setup released")
	}}
	r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: model, Audio: &mockChanAudioStream{chunks: make(chan []byte)}, InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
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

func TestTSPortCodexMedia2StreamTranslateOwnership(t *testing.T) {
	for _, tc := range []struct {
		name    string
		noParts bool
	}{
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should reject fullStream access after a result promise claimed the stream
		{"PromiseFirst", false},
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should support iterating fullStream before awaiting promises
		{"StreamFirst", false},
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should reject a second fullStream access
		{"SecondClaim", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := []provider.SpeechTranslationStreamPart{provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}}}
			if !tc.noParts {
				parts = append(parts, provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Hola"})
			}
			parts = append(parts, provider.SpeechTranslationStreamPart{Type: "finish", OutputText: "Hola", SourceText: "Hello"})
			r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: codexMediaTranslateFixture(parts...), Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
			switch tc.name {
			case "PromiseFirst":
				if got, err := r.TranslationText(); err != nil || got != "Hola" {
					t.Fatalf("result = %q, error = %v", got, err)
				}
				if _, err := r.FullStream(); err == nil || err.Error() != "fullStream cannot be accessed after a result promise." {
					t.Fatalf("second access = %v", err)
				}
			case "StreamFirst":
				got, err := codexMediaTranslateParts(t, r)
				want := []SpeechTranslationStreamPart{{Type: "output-text-delta", ID: "item-1", Delta: "Hola"}}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("parts = %#v, error = %v", got, err)
				}
				if got, err := r.TranslationText(); err != nil || got != "Hola" {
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
				if _, err := r.TranslationText(); err == nil {
					t.Fatal("result resolved after cancellation")
				}
			}
		})
	}
}

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should resolve a result promise while fullStream is actively consumed
func TestTSPortCodexMedia2StreamTranslateActiveConsumption(t *testing.T) {
	model := &mockSpeechTranslationModel{doStreamFn: nil}
	ch := make(chan provider.SpeechTranslationStreamPart, 3)
	model.doStreamFn = func(ctx context.Context, _ *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		return &provider.SpeechTranslationStreamResult{Stream: &liveProviderTranslationStream{ctx: ctx, parts: ch}}, nil
	}
	r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	s, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ch <- provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}}
	ch <- provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Hola"}
	got, err := s.Next()
	want := &SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Hola"}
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
		got, err := r.TranslationText()
		if err == nil && got != "Hola" {
			err = errors.New("unexpected final text")
		}
		resultDone <- err
	}()
	ch <- provider.SpeechTranslationStreamPart{Type: "finish", OutputText: "Hola", SourceText: "Hello"}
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

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should send args to doStream
func TestTSPortCodexMedia2StreamTranslateArgs(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	audio := newMockChanAudioStream([]byte{1, 2, 3})
	pm := map[string]interface{}{"mock": map[string]interface{}{"option": "value"}}
	format := &provider.AudioFormat{Type: "audio/pcm", Rate: intPtrT(24000)}
	var got *provider.SpeechTranslationStreamOptions
	model := &mockSpeechTranslationModel{doStreamFn: func(_ context.Context, opts *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		got = opts
		return translationSliceResult(provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
			provider.SpeechTranslationStreamPart{Type: "finish", SourceText: "Hello world", OutputText: "Hola mundo"}), nil
	}}
	r, err := StreamSpeechTranslation(ctx, StreamSpeechTranslationOptions{Model: model, Audio: audio, InputAudioFormat: codexMediaAudioFormat(),
		TargetLanguage: "es", SourceLanguage: "en", OutputAudioFormat: format, ProviderOptions: pm, IncludeRawChunks: true,
		Headers: map[string]string{"custom-request-header": "request-header-value"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := codexMediaTranslateParts(t, r); err != nil {
		t.Fatal(err)
	}
	want := &provider.SpeechTranslationStreamOptions{Audio: audio, InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es", SourceLanguage: "en",
		OutputAudioFormat: format, ProviderOptions: pm, AbortSignal: got.AbortSignal, IncludeRawChunks: true,
		Headers: map[string]string{"custom-request-header": "request-header-value", "user-agent": "ai/" + sdkversion.Version}}
	if got.AbortSignal == nil || got.AbortSignal.Err() != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("opts = %#v, want %#v with live merged signal", got, want)
	}
	cancel()
	if !errors.Is(got.AbortSignal.Err(), context.Canceled) {
		t.Fatalf("provider signal = %v", got.AbortSignal.Err())
	}
}

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should stream translation parts and resolve final metadata
func TestTSPortCodexMedia2StreamTranslateMetadata(t *testing.T) {
	t.Setenv("AI_SDK_LOG_WARNINGS", "")
	logs := core23LogWarnings(t)
	warnings := []types.Warning{{Type: "other", Message: "test warning"}}
	pm := map[string]interface{}{"mock": map[string]interface{}{"key": "value"}}
	start, end := 0.0, 1.0
	usage := &provider.SpeechTranslationUsage{InputAudioSeconds: &end, InputAudioTokens: intPtrT(10), OutputAudioTokens: intPtrT(20), InputTextTokens: intPtrT(2), OutputTextTokens: intPtrT(3)}
	m := codexMediaTranslateFixture(
		provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: warnings},
		provider.SpeechTranslationStreamPart{Type: "source-transcript-delta", ID: "item-1", Delta: "Hel"},
		provider.SpeechTranslationStreamPart{Type: "source-transcript-partial", ID: "item-1", Text: "Hello", StartSecond: &start, EndSecond: &end, ChannelIndex: new(int)},
		provider.SpeechTranslationStreamPart{Type: "source-transcript-final", ID: "item-1", Text: "Hello", StartSecond: &start, EndSecond: &end, ChannelIndex: new(int)},
		provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Ho"},
		provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "la"},
		provider.SpeechTranslationStreamPart{Type: "output-text-final", ID: "item-1", Text: "Hola"},
		provider.SpeechTranslationStreamPart{Type: "audio", ID: "item-1", AudioData: []byte{4, 5, 6}},
		provider.SpeechTranslationStreamPart{Type: "finish", SourceText: "Hello", OutputText: "Hola", DurationInSeconds: &end, Usage: usage, ProviderMetadata: pm},
	)
	r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: m, Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	parts, err := codexMediaTranslateParts(t, r)
	want := []SpeechTranslationStreamPart{
		{Type: "source-transcript-delta", ID: "item-1", Delta: "Hel"},
		{Type: "source-transcript-partial", ID: "item-1", Text: "Hello", StartSecond: &start, EndSecond: &end, ChannelIndex: new(int)},
		{Type: "source-transcript-final", ID: "item-1", Text: "Hello", StartSecond: &start, EndSecond: &end, ChannelIndex: new(int)},
		{Type: "output-text-delta", ID: "item-1", Delta: "Ho"},
		{Type: "output-text-delta", ID: "item-1", Delta: "la"},
		{Type: "output-text-final", ID: "item-1", Text: "Hola"},
		{Type: "audio", ID: "item-1", AudioData: []byte{4, 5, 6}},
	}
	if err != nil || !reflect.DeepEqual(parts, want) {
		t.Fatalf("parts = %#v, want %#v, error = %v", parts, want, err)
	}
	if got, err := r.SourceText(); err != nil || got != "Hello" {
		t.Fatalf("source = %q, %v", got, err)
	}
	if got, err := r.TranslationText(); err != nil || got != "Hola" {
		t.Fatalf("translation = %q, %v", got, err)
	}
	if got, err := r.DurationInSeconds(); err != nil || got == nil || *got != 1 {
		t.Fatalf("duration = %v, %v", got, err)
	}
	if got, err := r.Usage(); err != nil || !reflect.DeepEqual(got, usage) {
		t.Fatalf("usage = %#v, %v", got, err)
	}
	if got, err := r.Warnings(); err != nil || !reflect.DeepEqual(got, warnings) {
		t.Fatalf("warnings = %#v, %v", got, err)
	}
	resp := SpeechTranslationModelResponseMetadata{Timestamp: codexSpeechDate, ModelID: "test-model-id", Headers: map[string]string{"x-test": "value"}}
	if got, err := r.Response(); err != nil || !reflect.DeepEqual(got, resp) {
		t.Fatalf("response = %#v, %v", got, err)
	}
	if got, err := r.ProviderMetadata(); err != nil || !reflect.DeepEqual(got, pm) {
		t.Fatalf("provider metadata = %#v, %v", got, err)
	}
	wantLog := []LogWarningsOptions{{Warnings: warnings, Provider: "mock-provider", Model: "mock-model-id"}}
	if got := logs(); !reflect.DeepEqual(got, wantLog) {
		t.Fatalf("logged = %#v, want %#v", got, wantLog)
	}
}

func TestTSPortCodexMedia2StreamTranslateOutput(t *testing.T) {
	raw := map[string]interface{}{"event": "provider-event"}
	providerFailure := errors.New("provider error")
	for _, tc := range []struct {
		name                string
		middle              provider.SpeechTranslationStreamPart
		source, translation string
	}{
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should pass raw chunks through when includeRawChunks is enabled
		{"Raw", provider.SpeechTranslationStreamPart{Type: "raw", RawValue: raw}, "Hello", "Hola"},
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should succeed with an empty translationText for an audio-only stream
		{"AudioOnly", provider.SpeechTranslationStreamPart{Type: "audio", ID: "item-1", AudioData: []byte{4, 5, 6}}, "Hello", ""},
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should resolve sourceText to an empty string when only output text was produced
		{"OutputOnly", provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Hola"}, "", "Hola"},
		// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should pass error parts through on fullStream
		{"ErrorPart", provider.SpeechTranslationStreamPart{Type: "error", Err: providerFailure}, "Hello", "Hola"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := codexMediaTranslateFixture(provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
				tc.middle, provider.SpeechTranslationStreamPart{Type: "finish", SourceText: tc.source, OutputText: tc.translation})
			r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: model, Audio: newMockChanAudioStream([]byte{1, 2, 3}),
				InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es", IncludeRawChunks: tc.name == "Raw"})
			got, err := codexMediaTranslateParts(t, r)
			want := []SpeechTranslationStreamPart{{Type: tc.middle.Type, ID: tc.middle.ID, Delta: tc.middle.Delta, AudioData: tc.middle.AudioData, RawValue: tc.middle.RawValue, Err: tc.middle.Err}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("parts = %#v, want %#v, error = %v", got, want, err)
			}
			if tc.name == "AudioOnly" || tc.name == "OutputOnly" {
				if source, err := r.SourceText(); err != nil || source != tc.source {
					t.Fatalf("source = %q, %v", source, err)
				}
			}
			if tc.name != "Raw" {
				if text, err := r.TranslationText(); err != nil || text != tc.translation {
					t.Fatalf("translation = %q, %v", text, err)
				}
			}
		})
	}
}

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should resolve the result promises without consuming fullStream
func TestTSPortCodexMedia2StreamTranslateImplicitConsumption(t *testing.T) {
	duration := 1.0
	m := codexMediaTranslateFixture(provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Hola"},
		provider.SpeechTranslationStreamPart{Type: "finish", SourceText: "Hello", OutputText: "Hola", DurationInSeconds: &duration})
	r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: m, Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	if got, err := r.TranslationText(); err != nil || got != "Hola" {
		t.Fatalf("translation = %q, %v", got, err)
	}
	if got, err := r.SourceText(); err != nil || got != "Hello" {
		t.Fatalf("source = %q, %v", got, err)
	}
	if got, err := r.Warnings(); err != nil || !reflect.DeepEqual(got, []types.Warning{}) {
		t.Fatalf("warnings = %#v, %v", got, err)
	}
}

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should cancel the model stream when fullStream is cancelled early
func TestTSPortCodexMedia2StreamTranslateEarlyClose(t *testing.T) {
	providerClosed := make(chan struct{})
	ch := make(chan provider.SpeechTranslationStreamPart, 3)
	ch <- provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}}
	ch <- provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "Ho"}
	ch <- provider.SpeechTranslationStreamPart{Type: "output-text-delta", ID: "item-1", Delta: "la"}
	m := &mockSpeechTranslationModel{doStreamFn: func(ctx context.Context, _ *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
		return &provider.SpeechTranslationStreamResult{Stream: &liveProviderTranslationStream{ctx: ctx, parts: ch, onClose: func() { close(providerClosed) }}, Response: codexMediaStreamResponse()}, nil
	}}
	r := codexMediaTranslateRun(t, StreamSpeechTranslationOptions{Model: m, Audio: newMockChanAudioStream([]byte{1, 2, 3}), InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	stream, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	part, err := stream.Next()
	if err != nil || part.Type != "output-text-delta" {
		t.Fatalf("part = %#v, error = %v", part, err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-providerClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("provider stream was not closed")
	}
	if _, err := r.TranslationText(); err == nil {
		t.Fatal("cancelled translation resolved")
	}
}

// TS: packages/ai/src/translate/stream-translate.test.ts :: streamSpeechTranslation > should log a deprecation warning and delegate to streamSpeechTranslation
func TestTSPortCodexMedia2StreamTranslateDeprecated(t *testing.T) {
	t.Setenv("AI_SDK_LOG_WARNINGS", "")
	resetLogWarningsState(nil)
	t.Cleanup(func() { resetLogWarningsState(nil) })
	logs := core23LogWarnings(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	m := codexMediaTranslateFixture(provider.SpeechTranslationStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		provider.SpeechTranslationStreamPart{Type: "finish", SourceText: "Hello", OutputText: "Hola"})
	r, err := ExperimentalStreamTranslate(ctx, StreamSpeechTranslationOptions{Model: m, Audio: newMockChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: codexMediaAudioFormat(), TargetLanguage: "es"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.TranslationText(); err != nil || got != "Hola" {
		t.Fatalf("translation = %q, %v", got, err)
	}
	want := LogWarningsOptions{Warnings: []types.Warning{{Type: "deprecated", Setting: "experimental_streamTranslate", Message: "Use streamSpeechTranslation instead."}}}
	if got := logs(); len(got) == 0 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("warnings = %#v, want first warning %#v", got, want)
	}
}
