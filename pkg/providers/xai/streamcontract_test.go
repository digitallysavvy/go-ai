package xai

import (
	"testing"

	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/xai/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "xaiResponsesStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &xaiResponsesStream{reader: body, parser: streaming.NewSSEParser(body), toolAccum: map[int]*xaiResponsesToolAccum{}, itemTypes: map[int]string{}}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "xaiTranscriptionStream", func(t *testing.T) streamcontract.Subject {
		s := &xaiTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "xaiBatchResultsStream", func(t *testing.T) streamcontract.Subject {
		s := &xaiBatchResultsStream{ctx: context.Background(), batch: NewBatch(New(Config{APIKey: "k"})), buffer: make([]xaiBatchResultWire, 50), done: true}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Finite: true}
	},
		streamcontract.KnownDefect(streamcontract.CaseNextAfterClose, "th-J-D1, see cr-th-J.md: Close is a no-op"),
		streamcontract.KnownDefect(streamcontract.CaseCloseInsideLoop, "th-J-D1, see cr-th-J.md: Close is a no-op"))
}
