package ai

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// contractBatchInner is a provider.BatchV4ItemResultStream that blocks in Next
// until Close, like a provider stream waiting on a quiet connection.
type contractBatchInner struct {
	closed chan struct{}
	once   sync.Once
}

func (s *contractBatchInner) Next() (*provider.BatchV4ItemResult, error) {
	<-s.closed
	return nil, errors.New("closed")
}
func (s *contractBatchInner) Err() error { return nil }
func (s *contractBatchInner) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv that no earlier test covers. Reproduce
// one type with go test -race -run 'StreamCloseContract/<type>' ./pkg/ai/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "BatchResultsStream", func(t *testing.T) streamcontract.Subject {
		inner := &contractBatchInner{closed: make(chan struct{})}
		ctx, cancel := context.WithCancel(context.Background())
		s := &BatchResultsStream{inner: inner, ctx: ctx, cancel: cancel}
		return streamcontract.Subject{
			Next:    func() error { _, err := s.Next(); return err },
			Close:   s.Close,
			Err:     s.Err,
			Release: func() { _ = s.Close() },
		}
	})
	streamcontract.Run(t, "alreadyConsumedStream", func(t *testing.T) streamcontract.Subject {
		var s alreadyConsumedStream
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Finite: true}
	})
	streamcontract.Run(t, "stepInterruptedStream", func(t *testing.T) streamcontract.Subject {
		var s stepInterruptedStream
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Finite: true}
	})
	streamcontract.Run(t, "simulatedReadableStream", func(t *testing.T) streamcontract.Subject {
		chunks := make([]provider.StreamChunk, 50)
		s := &simulatedReadableStream{chunks: chunks}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Finite: true}
	},
		streamcontract.KnownDefect(streamcontract.CaseNextAfterClose, "th-J-D1, see cr-th-J.md: Close is a no-op"),
		streamcontract.KnownDefect(streamcontract.CaseCloseInsideLoop, "th-J-D1, see cr-th-J.md: Close is a no-op"))

	speech := func(t *testing.T) *StreamSpeechResult {
		bs := newBlockingSpeechStream()
		model := &mockStreamingSpeechModel{doStream: func(ctx context.Context, opts *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
			return &provider.SpeechStreamResult{Stream: bs}, nil
		}}
		res, err := ExperimentalStreamSpeech(context.Background(), StreamSpeechOptions{Model: model, Text: "x"})
		if err != nil {
			t.Fatalf("ExperimentalStreamSpeech: %v", err)
		}
		return res
	}
	streamcontract.Run(t, "speechFullStream", func(t *testing.T) streamcontract.Subject {
		s, err := speech(t).FullStream()
		if err != nil {
			t.Fatalf("FullStream: %v", err)
		}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "speechAudioStream", func(t *testing.T) streamcontract.Subject {
		s, err := speech(t).AudioStream()
		if err != nil {
			t.Fatalf("AudioStream: %v", err)
		}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "transcriptionFullStream", func(t *testing.T) streamcontract.Subject {
		model := &mockTranscriptionStreamerModel{doStreamFn: func(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
			return &provider.TranscriptionStreamResult{Stream: &liveProviderTranscriptionStream{ctx: ctx, parts: make(chan provider.TranscriptionStreamPart)}}, nil
		}}
		res, err := ExperimentalStreamTranscribe(context.Background(), StreamTranscribeOptions{Model: model, Audio: newMockChanAudioStream()})
		if err != nil {
			t.Fatalf("ExperimentalStreamTranscribe: %v", err)
		}
		s, err := res.FullStream()
		if err != nil {
			t.Fatalf("FullStream: %v", err)
		}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "translationFullStream", func(t *testing.T) streamcontract.Subject {
		model := &mockSpeechTranslationModel{doStreamFn: func(ctx context.Context, opts *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
			return &provider.SpeechTranslationStreamResult{Stream: &liveProviderTranslationStream{ctx: ctx, parts: make(chan provider.SpeechTranslationStreamPart)}}, nil
		}}
		res, err := ExperimentalStreamTranslate(context.Background(), StreamTranslateOptions{Model: model, Audio: newMockChanAudioStream(), TargetLanguage: "es"})
		if err != nil {
			t.Fatalf("ExperimentalStreamTranslate: %v", err)
		}
		s, err := res.FullStream()
		if err != nil {
			t.Fatalf("FullStream: %v", err)
		}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
}
