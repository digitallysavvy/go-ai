package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/harness/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "chunkChannelStream", func(t *testing.T) streamcontract.Subject {
		s := newChunkChannelStream()
		for i := 0; i < 50; i++ {
			s.push(provider.StreamChunk{})
		}
		s.closeOK()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Finite: true}
	},
		streamcontract.KnownDefect(streamcontract.CaseNextAfterClose, "th-J-D1, see cr-th-J.md: Close is a no-op"),
		streamcontract.KnownDefect(streamcontract.CaseCloseInsideLoop, "th-J-D1, see cr-th-J.md: Close is a no-op"))
}
