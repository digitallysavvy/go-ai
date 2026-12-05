package minimax

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/minimax/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "warningsAppendStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &warningsAppendStream{inner: streaming.NewOpenAICompatStream(body, func(string) types.FinishReason { return types.FinishReasonStop })}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
}
