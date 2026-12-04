package ai

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r119integSlowPanic is a panic value whose text is made only after the
// consumer got its terminal result (or after a bound): it holds the pipe's
// guard between "the fault happened" and "the fault is recorded", so a
// terminal state published before the record is seen by the consumer every
// time instead of in a window of a few instructions. The bound only ends the
// widening for a correct pipe (whose consumer waits for the record); it is not
// an assertion.
type r119integSlowPanic struct{ consumerDone <-chan struct{} }

func (p r119integSlowPanic) Error() string {
	select {
	case <-p.consumerDone:
	case <-time.After(2 * time.Second):
	}
	return "r119integ slow panic value"
}

type r119integPanicTranscription struct{ v any }

func (s r119integPanicTranscription) Next() (*provider.TranscriptionStreamPart, error) { panic(s.v) }
func (r119integPanicTranscription) Err() error                                         { return nil }
func (r119integPanicTranscription) Close() error                                       { return nil }

type r119integPanicTranslation struct{ v any }

func (s r119integPanicTranslation) Next() (*provider.SpeechTranslationStreamPart, error) {
	panic(s.v)
}
func (r119integPanicTranslation) Err() error   { return nil }
func (r119integPanicTranslation) Close() error { return nil }

type r119integPanicSpeech struct{ v any }

func (s r119integPanicSpeech) Next() (*provider.SpeechStreamPart, error) { panic(s.v) }
func (r119integPanicSpeech) Err() error                                  { return nil }
func (r119integPanicSpeech) Close() error                                { return nil }

type r119integIdleAudio struct{}

func (r119integIdleAudio) Next(ctx context.Context) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (r119integIdleAudio) Cancel(error) {}

// Round 119 integration (found by the WS merge-interaction test): the speech,
// transcription and translation pipes of pkg/ai close the result channel in
// the pipe body's own deferred call, which runs before the pipe's guard
// records a fault of the caller's model stream. A consumer waiting in
// FullStream.Next saw the closed channel with no final error yet and got a
// clean io.EOF for a stream that failed (the class of providers P1, in
// pkg/ai). The consumer must get the fault, for every kind of panic value
// (a value whose text method calls runtime.Goexit ended the guard before its
// record when the text was made with cycleguard.Sprint).
func TestR119integPipeFaultIsNeverACleanEnd(t *testing.T) {
	type next func() error
	entries := map[string]func(ctx context.Context, v any) (next, func(), error){
		"transcription": func(ctx context.Context, v any) (next, func(), error) {
			m := &mockTranscriptionStreamerModel{doStreamFn: func(context.Context, *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
				return &provider.TranscriptionStreamResult{Stream: r119integPanicTranscription{v}}, nil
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
		"translation": func(ctx context.Context, v any) (next, func(), error) {
			m := &mockSpeechTranslationModel{doStreamFn: func(context.Context, *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
				return &provider.SpeechTranslationStreamResult{Stream: r119integPanicTranslation{v}}, nil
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
		"speech": func(ctx context.Context, v any) (next, func(), error) {
			m := &mockStreamingSpeechModel{doStream: func(context.Context, *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
				return &provider.SpeechStreamResult{Stream: r119integPanicSpeech{v}}, nil
			}}
			res, err := ExperimentalStreamSpeech(ctx, StreamSpeechOptions{Model: m, Text: "hi"})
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
	values := []string{"slow"}
	for _, pv := range panicvals.All() {
		values = append(values, pv.Name)
	}
	for name, open := range entries {
		for _, vname := range values {
			name, open, vname := name, open, vname
			t.Run(name+"/"+vname, func(t *testing.T) {
				snap := gosnap.Take()
				consumerDone := make(chan struct{})
				var v any = r119integSlowPanic{consumerDone}
				for _, pv := range panicvals.All() {
					if pv.Name == vname {
						v = pv.V
					}
				}
				nx, closeFn, err := open(context.Background(), v)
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
				if terminal == nil || errors.Is(terminal, io.EOF) {
					t.Fatalf("the model stream panicked, the consumer got a clean end: %v", terminal)
				}
			})
		}
	}
}
