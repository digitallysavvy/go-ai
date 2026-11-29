package quiverai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/quiverai/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "quiverAIStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &quiverAIStream{inner: streaming.NewOpenAICompatStream(body, func(string) types.FinishReason { return types.FinishReasonStop })}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	},
		streamcontract.KnownDefect(streamcontract.CaseNextAfterClose, "th-J-D2, see cr-th-J.md: first Next returns stream-start after Close"),
		streamcontract.KnownDefect(streamcontract.CaseCloseInsideLoop, "th-J-D2, see cr-th-J.md: first Next returns stream-start after Close"))
	streamcontract.Run(t, "quiverAIStream_afterStart", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &quiverAIStream{inner: streaming.NewOpenAICompatStream(body, func(string) types.FinishReason { return types.FinishReasonStop })}
		if _, err := s.Next(); err != nil { // the synthetic stream-start chunk
			t.Fatalf("first Next: %v", err)
		}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
}
