package deepseek

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/deepseek/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "deepseekStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &deepseekStream{reader: body, parser: streaming.NewSSEParser(body), toolCallTracker: streaming.NewStreamingToolCallTracker()}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "deepseekResponsesStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &deepseekResponsesStream{reader: body, parser: streaming.NewSSEParser(body)}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	},
		streamcontract.KnownDefect(streamcontract.CaseNextAfterClose, "th-J-D2, see cr-th-J.md: first Next returns stream-start after Close"),
		streamcontract.KnownDefect(streamcontract.CaseCloseInsideLoop, "th-J-D2, see cr-th-J.md: first Next returns stream-start after Close"))
	streamcontract.Run(t, "deepseekResponsesStream_afterStart", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &deepseekResponsesStream{reader: body, parser: streaming.NewSSEParser(body)}
		if _, err := s.Next(); err != nil { // the synthetic stream-start chunk
			t.Fatalf("first Next: %v", err)
		}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
}
