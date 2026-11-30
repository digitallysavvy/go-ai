package anthropic

import (
	"testing"

	"bufio"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/anthropic/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "anthropicStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &anthropicStream{reader: body, parser: streaming.NewSSEParser(body), contentBlocks: map[int]*streamContentBlock{}}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "anthropicBatchResultsStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &anthropicBatchResultsStream{scanner: bufio.NewScanner(body), body: body, maxLineBytes: 1 << 20}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
}
