package ai

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r112gradProviderError is a typed provider error used to prove errors.Is /
// errors.As reach the provider failure through the result promises.
type r112gradProviderError struct{ Code string }

func (e *r112gradProviderError) Error() string { return "provider quota exceeded: " + e.Code }

func r112gradTranscribe(parts ...provider.TranscriptionStreamPart) StreamTranscriptionOptions {
	return StreamTranscriptionOptions{
		Model: &mockTranscriptionStreamerModel{doStreamFn: func(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
			return sliceStreamResult(parts...), nil
		}},
		Audio: newMockChanAudioStream(),
	}
}

func r112gradTranslate(parts ...provider.SpeechTranslationStreamPart) StreamSpeechTranslationOptions {
	return StreamSpeechTranslationOptions{
		Model: &mockSpeechTranslationModel{doStreamFn: func(ctx context.Context, opts *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
			return translationSliceResult(parts...), nil
		}},
		Audio:          newMockChanAudioStream(),
		TargetLanguage: "es",
	}
}

func r112gradTsPart(typ string) provider.TranscriptionStreamPart {
	return provider.TranscriptionStreamPart{Type: typ}
}

func r112gradTrPart(typ string) provider.SpeechTranslationStreamPart {
	return provider.SpeechTranslationStreamPart{Type: typ}
}

func r112gradAssertCause(t *testing.T, err error, want *r112gradProviderError) {
	t.Helper()
	var got *r112gradProviderError
	if !errors.As(err, &got) || got != want {
		t.Fatalf("errors.As did not reach the provider error: err=%v", err)
	}
	if !errors.Is(err, want) {
		t.Fatalf("errors.Is did not reach the provider error: err=%v", err)
	}
}

// TS stream-transcribe.test.ts "when the provider reports an error part".
func TestR112GradTranscription_ErrorCause(t *testing.T) {
	pe := &r112gradProviderError{Code: "quota"}
	errPart := provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeError, Err: pe}
	start := r112gradTsPart(provider.TranscriptionStreamPartTypeStreamStart)

	t.Run("cause when the stream ends without a transcript", func(t *testing.T) {
		res, err := StreamTranscription(context.Background(), r112gradTranscribe(start, errPart))
		if err != nil {
			t.Fatal(err)
		}
		_, err = res.Text()
		if !IsNoTranscriptGeneratedError(err) || err.Error() != "No transcript generated." {
			t.Fatalf("err = %v", err)
		}
		r112gradAssertCause(t, err, pe)
	})
	t.Run("cause when the stream finishes with an empty transcript", func(t *testing.T) {
		fin := r112gradTsPart(provider.TranscriptionStreamPartTypeFinish)
		res, _ := StreamTranscription(context.Background(), r112gradTranscribe(start, errPart, fin))
		_, err := res.Text()
		if !IsNoTranscriptGeneratedError(err) {
			t.Fatalf("err = %v", err)
		}
		r112gradAssertCause(t, err, pe)
	})
	t.Run("resolves when the stream recovers after the error part", func(t *testing.T) {
		fin := r112gradTsPart(provider.TranscriptionStreamPartTypeFinish)
		fin.FinishText = "Hello"
		res, _ := StreamTranscription(context.Background(), r112gradTranscribe(start, errPart, fin))
		text, err := res.Text()
		if err != nil || text != "Hello" {
			t.Fatalf("text=%q err=%v", text, err)
		}
	})
	t.Run("latest error part wins", func(t *testing.T) {
		pe2 := &r112gradProviderError{Code: "second"}
		second := provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeError, Err: pe2}
		res, _ := StreamTranscription(context.Background(), r112gradTranscribe(start, errPart, second))
		_, err := res.Text()
		r112gradAssertCause(t, err, pe2)
	})
	t.Run("no cause without a provider error", func(t *testing.T) {
		res, _ := StreamTranscription(context.Background(), r112gradTranscribe(start))
		_, err := res.Text()
		var typed *NoTranscriptGeneratedError
		if !errors.As(err, &typed) || typed.Cause != nil || errors.Unwrap(err) != nil {
			t.Fatalf("err = %v, want no cause", err)
		}
	})
	t.Run("non-error payload stays inspectable", func(t *testing.T) {
		part := provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeError, Err: "boom"}
		res, _ := StreamTranscription(context.Background(), r112gradTranscribe(start, part))
		_, err := res.Text()
		if cause := errors.Unwrap(err); cause == nil || cause.Error() != "boom" {
			t.Fatalf("cause = %v", cause)
		}
	})
	t.Run("setup error reaches errors.As", func(t *testing.T) {
		model := &mockTranscriptionStreamerModel{doStreamFn: func(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
			return nil, fmt.Errorf("setup: %w", pe)
		}}
		res, _ := StreamTranscription(context.Background(), StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream()})
		_, err := res.Text()
		r112gradAssertCause(t, err, pe)
	})
	t.Run("stream error reaches errors.As", func(t *testing.T) {
		model := &mockTranscriptionStreamerModel{doStreamFn: func(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
			return &provider.TranscriptionStreamResult{Stream: &r112gradErrTsStream{err: pe}}, nil
		}}
		res, _ := StreamTranscription(context.Background(), StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream()})
		_, err := res.Text()
		r112gradAssertCause(t, err, pe)
	})
}

type r112gradErrTsStream struct{ err error }

func (s *r112gradErrTsStream) Next() (*provider.TranscriptionStreamPart, error) { return nil, s.err }
func (s *r112gradErrTsStream) Err() error                                       { return s.err }
func (s *r112gradErrTsStream) Close() error                                     { return nil }

type r112gradErrTrStream struct{ err error }

func (s *r112gradErrTrStream) Next() (*provider.SpeechTranslationStreamPart, error) {
	return nil, s.err
}
func (s *r112gradErrTrStream) Err() error   { return s.err }
func (s *r112gradErrTrStream) Close() error { return nil }

// TS stream-translate.test.ts "when the provider reports an error part".
func TestR112GradTranslation_ErrorCause(t *testing.T) {
	pe := &r112gradProviderError{Code: "quota"}
	errPart := provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeError, Err: pe}
	start := r112gradTrPart(provider.SpeechTranslationStreamPartTypeStreamStart)

	t.Run("cause when the stream ends without a translation", func(t *testing.T) {
		res, err := StreamSpeechTranslation(context.Background(), r112gradTranslate(start, errPart))
		if err != nil {
			t.Fatal(err)
		}
		_, err = res.TranslationText()
		if !IsNoTranslationGeneratedError(err) || err.Error() != "No translation generated." {
			t.Fatalf("err = %v", err)
		}
		r112gradAssertCause(t, err, pe)
	})
	t.Run("cause when the stream finishes without output", func(t *testing.T) {
		fin := r112gradTrPart(provider.SpeechTranslationStreamPartTypeFinish)
		res, _ := StreamSpeechTranslation(context.Background(), r112gradTranslate(start, errPart, fin))
		_, err := res.TranslationText()
		if !IsNoTranslationGeneratedError(err) {
			t.Fatalf("err = %v", err)
		}
		r112gradAssertCause(t, err, pe)
	})
	t.Run("resolves when the stream recovers after the error part", func(t *testing.T) {
		fin := r112gradTrPart(provider.SpeechTranslationStreamPartTypeFinish)
		fin.OutputText = "Hola"
		res, _ := StreamSpeechTranslation(context.Background(), r112gradTranslate(start, errPart, fin))
		text, err := res.TranslationText()
		if err != nil || text != "Hola" {
			t.Fatalf("text=%q err=%v", text, err)
		}
	})
	t.Run("latest error part wins", func(t *testing.T) {
		pe2 := &r112gradProviderError{Code: "second"}
		second := provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeError, Err: pe2}
		res, _ := StreamSpeechTranslation(context.Background(), r112gradTranslate(start, errPart, second))
		_, err := res.TranslationText()
		r112gradAssertCause(t, err, pe2)
	})
	t.Run("no cause without a provider error", func(t *testing.T) {
		res, _ := StreamSpeechTranslation(context.Background(), r112gradTranslate(start))
		_, err := res.TranslationText()
		var typed *NoTranslationGeneratedError
		if !errors.As(err, &typed) || typed.Cause != nil || errors.Unwrap(err) != nil {
			t.Fatalf("err = %v, want no cause", err)
		}
	})
	t.Run("setup error reaches errors.As", func(t *testing.T) {
		model := &mockSpeechTranslationModel{doStreamFn: func(ctx context.Context, opts *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
			return nil, fmt.Errorf("setup: %w", pe)
		}}
		res, _ := StreamSpeechTranslation(context.Background(), StreamSpeechTranslationOptions{Model: model, Audio: newMockChanAudioStream(), TargetLanguage: "es"})
		_, err := res.TranslationText()
		r112gradAssertCause(t, err, pe)
	})
	t.Run("stream error reaches errors.As", func(t *testing.T) {
		model := &mockSpeechTranslationModel{doStreamFn: func(ctx context.Context, opts *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
			return &provider.SpeechTranslationStreamResult{Stream: &r112gradErrTrStream{err: pe}}, nil
		}}
		res, _ := StreamSpeechTranslation(context.Background(), StreamSpeechTranslationOptions{Model: model, Audio: newMockChanAudioStream(), TargetLanguage: "es"})
		_, err := res.TranslationText()
		r112gradAssertCause(t, err, pe)
	})
}

// TS "experimental_streamTranscribe > should log a deprecation warning and
// delegate to streamTranscription", plus a differential check that the
// wrapper returns results identical to the stable name.
func TestR112GradExperimentalStreamTranscribe_WarnsOnceAndMatchesStable(t *testing.T) {
	buf := setupLogWarnings(t)
	fin := r112gradTsPart(provider.TranscriptionStreamPartTypeFinish)
	fin.FinishText = "Hello"
	fin.Segments = []provider.TranscriptSegment{{Text: "Hello", StartSecond: 0, EndSecond: 1}}
	parts := []provider.TranscriptionStreamPart{r112gradTsPart(provider.TranscriptionStreamPartTypeStreamStart), fin}

	stable, err := StreamTranscription(context.Background(), r112gradTranscribe(parts...))
	if err != nil {
		t.Fatal(err)
	}
	var old *StreamTranscriptionResult
	var oldOpts StreamTranscribeOptions = r112gradTranscribe(parts...) //nolint:staticcheck // QF1011: the deprecated alias type is the point // deprecated alias type
	for i := 0; i < 2; i++ {
		old, err = ExperimentalStreamTranscribe(context.Background(), oldOpts)
		if err != nil {
			t.Fatal(err)
		}
		oldOpts = r112gradTranscribe(parts...)
	}

	for name, get := range map[string]func(*StreamTranscriptionResult) (interface{}, error){
		"text":     func(r *StreamTranscriptionResult) (interface{}, error) { return r.Text() },
		"segments": func(r *StreamTranscriptionResult) (interface{}, error) { return r.Segments() },
		"warnings": func(r *StreamTranscriptionResult) (interface{}, error) { return r.Warnings() },
		"language": func(r *StreamTranscriptionResult) (interface{}, error) { return r.Language() },
		"metadata": func(r *StreamTranscriptionResult) (interface{}, error) { return r.ProviderMetadata() },
		"responses": func(r *StreamTranscriptionResult) (interface{}, error) {
			return r.Responses()
		},
	} {
		a, aerr := get(stable)
		b, berr := get(old)
		if aerr != nil || berr != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("%s differs: stable=%v,%v deprecated=%v,%v", name, a, aerr, b, berr)
		}
	}

	lines := logLines(buf)
	want := `[AISDK_DEP_EXPERIMENTAL_STREAM_TRANSCRIBE] AI SDK Warning: Deprecated: "experimental_streamTranscribe". Use streamTranscription instead.`
	if len(lines) != 2 || lines[1] != want {
		t.Fatalf("lines = %v, want first-warning line plus one coded warning", lines)
	}
}

func TestR112GradExperimentalStreamTranslate_WarnsOnceAndMatchesStable(t *testing.T) {
	buf := setupLogWarnings(t)
	fin := r112gradTrPart(provider.SpeechTranslationStreamPartTypeFinish)
	fin.SourceText = "hello"
	fin.OutputText = "hola"
	parts := []provider.SpeechTranslationStreamPart{r112gradTrPart(provider.SpeechTranslationStreamPartTypeStreamStart), fin}

	stable, err := StreamSpeechTranslation(context.Background(), r112gradTranslate(parts...))
	if err != nil {
		t.Fatal(err)
	}
	var old *StreamTranslationResult // deprecated alias type
	for i := 0; i < 2; i++ {
		var oldOpts StreamTranslateOptions = r112gradTranslate(parts...) //nolint:staticcheck // QF1011: the deprecated alias type is the point
		old, err = ExperimentalStreamTranslate(context.Background(), oldOpts)
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, get := range map[string]func(*StreamSpeechTranslationResult) (interface{}, error){
		"source":      func(r *StreamSpeechTranslationResult) (interface{}, error) { return r.SourceText() },
		"translation": func(r *StreamSpeechTranslationResult) (interface{}, error) { return r.TranslationText() },
		"warnings":    func(r *StreamSpeechTranslationResult) (interface{}, error) { return r.Warnings() },
		"duration":    func(r *StreamSpeechTranslationResult) (interface{}, error) { return r.DurationInSeconds() },
		"metadata":    func(r *StreamSpeechTranslationResult) (interface{}, error) { return r.ProviderMetadata() },
		"response":    func(r *StreamSpeechTranslationResult) (interface{}, error) { return r.Response() },
	} {
		a, aerr := get(stable)
		b, berr := get(old)
		if aerr != nil || berr != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("%s differs: stable=%v,%v deprecated=%v,%v", name, a, aerr, b, berr)
		}
	}
	lines := logLines(buf)
	want := `[AISDK_DEP_EXPERIMENTAL_STREAM_TRANSLATE] AI SDK Warning: Deprecated: "experimental_streamTranslate". Use streamSpeechTranslation instead.`
	if len(lines) != 2 || lines[1] != want {
		t.Fatalf("lines = %v", lines)
	}
	if strings.Contains(strings.Join(lines, "\n"), "TRANSCRIBE") {
		t.Fatal("translate wrapper must not emit the transcribe code")
	}
}
