package google

import (
	"testing"

	"bufio"
	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/google/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "googleLiveSpeechTranslationStream", func(t *testing.T) streamcontract.Subject {
		s := &googleLiveSpeechTranslationStream{Session: wsutil.NewSession[provider.SpeechTranslationStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "googleLiveTranscriptionStream", func(t *testing.T) streamcontract.Subject {
		s := &googleLiveTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "googleBatchFileResultsStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &googleBatchFileResultsStream{batch: &Batch{}, scanner: bufio.NewScanner(body), body: body, maxLineBytes: 1 << 20}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "googleBatchInlineResultsStream", func(t *testing.T) streamcontract.Subject {
		s := &googleBatchInlineResultsStream{batch: &Batch{}, results: make([]googleBatchInlinedResponseWire, 50)}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Finite: true}
	},
		streamcontract.KnownDefect(streamcontract.CaseNextAfterClose, "th-J-D1, see cr-th-J.md: Close is a no-op"),
		streamcontract.KnownDefect(streamcontract.CaseCloseInsideLoop, "th-J-D1, see cr-th-J.md: Close is a no-op"))
	streamcontract.Run(t, "sliceTextStream", func(t *testing.T) streamcontract.Subject {
		s := &sliceTextStream{chunks: make([]*provider.StreamChunk, 50)}
		for i := range s.chunks {
			s.chunks[i] = &provider.StreamChunk{}
		}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Finite: true}
	},
		streamcontract.KnownDefect(streamcontract.CaseNextAfterClose, "th-J-D1, see cr-th-J.md: Close is a no-op"),
		streamcontract.KnownDefect(streamcontract.CaseCloseInsideLoop, "th-J-D1, see cr-th-J.md: Close is a no-op"))
}
