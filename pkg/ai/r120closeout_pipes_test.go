package ai

import (
	"context"
	"errors"
	"io"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 120 closeout: the transcription and translation pipes close the
// model's stream (the caller's code) in the done of the pipe goroutine, not in a
// defer of its body. A stream that ends cleanly but whose Close panics (any
// value, the slow value of round 119 included) or ends the goroutine fails the
// result: the consumer never sees a clean end, because the fault is recorded
// before the channel closes; and a Close that works is a clean end (control).
type r120coFinishTranscription struct {
	i      int
	closeF func()
}

func (s *r120coFinishTranscription) Next() (*provider.TranscriptionStreamPart, error) {
	s.i++
	switch s.i {
	case 1:
		return &provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinal, ID: "1", Text: "hi"}, nil
	case 2:
		return &provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinish, FinishText: "hi"}, nil
	}
	return nil, io.EOF
}
func (*r120coFinishTranscription) Err() error { return nil }
func (s *r120coFinishTranscription) Close() error {
	if s.closeF != nil {
		s.closeF()
	}
	return nil
}

type r120coFinishTranslation struct {
	i      int
	closeF func()
}

func (s *r120coFinishTranslation) Next() (*provider.SpeechTranslationStreamPart, error) {
	s.i++
	switch s.i {
	case 1:
		return &provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeOutputTextFinal, Text: "hola"}, nil
	case 2:
		return &provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeFinish, OutputText: "hola"}, nil
	}
	return nil, io.EOF
}
func (*r120coFinishTranslation) Err() error { return nil }
func (s *r120coFinishTranslation) Close() error {
	if s.closeF != nil {
		s.closeF()
	}
	return nil
}

func TestR120closeoutPipeCloseFaultFailsTheResult(t *testing.T) {
	type open func(ctx context.Context, closeF func()) (func() error, func(), error)
	entries := map[string]open{
		"transcription": func(ctx context.Context, closeF func()) (func() error, func(), error) {
			m := &mockTranscriptionStreamerModel{doStreamFn: func(context.Context, *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
				return &provider.TranscriptionStreamResult{Stream: &r120coFinishTranscription{closeF: closeF}}, nil
			}}
			res, err := StreamTranscription(ctx, StreamTranscriptionOptions{Model: m, Audio: r119integIdleAudio{}, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
			if err != nil {
				return nil, nil, err
			}
			fs, err := res.FullStream()
			if err != nil {
				return nil, nil, err
			}
			return func() error { _, err := fs.Next(); return err }, func() { _ = fs.Close() }, nil
		},
		"translation": func(ctx context.Context, closeF func()) (func() error, func(), error) {
			m := &mockSpeechTranslationModel{doStreamFn: func(context.Context, *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
				return &provider.SpeechTranslationStreamResult{Stream: &r120coFinishTranslation{closeF: closeF}}, nil
			}}
			res, err := StreamSpeechTranslation(ctx, StreamSpeechTranslationOptions{Model: m, Audio: r119integIdleAudio{}, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}, TargetLanguage: "es"})
			if err != nil {
				return nil, nil, err
			}
			fs, err := res.FullStream()
			if err != nil {
				return nil, nil, err
			}
			return func() error { _, err := fs.Next(); return err }, func() { _ = fs.Close() }, nil
		},
	}
	faults := []string{"none", "slow", "goexit"}
	for _, pv := range panicvals.All() {
		faults = append(faults, pv.Name)
	}
	for name, openFn := range entries {
		for _, fname := range faults {
			name, openFn, fname := name, openFn, fname
			t.Run(name+"/"+fname, func(t *testing.T) {
				snap := gosnap.Take()
				consumerDone := make(chan struct{})
				var closeF func()
				switch fname {
				case "none":
				case "slow":
					closeF = func() { panic(r119integSlowPanic{consumerDone}) }
				case "goexit":
					closeF = runtime.Goexit
				default:
					for _, pv := range panicvals.All() {
						if pv.Name == fname {
							v := pv.V
							closeF = func() { panic(v) }
						}
					}
				}
				nx, closeFn, err := openFn(context.Background(), closeF)
				if err != nil {
					t.Fatal(err)
				}
				got := make(chan error, 1)
				go func() {
					var err error
					for err == nil {
						err = nx()
					}
					close(consumerDone)
					got <- err
				}()
				var terminal error
				select {
				case terminal = <-got:
				case <-time.After(60 * time.Second): // failure net only
					t.Fatal("the consumer never got a terminal result (hang)")
				}
				closeFn()
				snap.Settled(t)
				if fname == "none" {
					if !errors.Is(terminal, io.EOF) {
						t.Fatalf("a clean stream ended with %v", terminal)
					}
					return
				}
				if terminal == nil || errors.Is(terminal, io.EOF) {
					t.Fatalf("the model stream's Close faulted, the consumer got a clean end: %v", terminal)
				}
			})
		}
	}
}
