package tui

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/tui/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "transportTextStream", func(t *testing.T) streamcontract.Subject {
		s := newTransportTextStream(make(chan ai.UIMessageChunk), make(chan error))
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err}
	})
}
