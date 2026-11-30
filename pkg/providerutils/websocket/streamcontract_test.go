package websocket

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over Session. A provider's run goroutine, which
// dials the socket, is replaced by one that ends the part channel when the
// session context is done, as the real ones do (defer CloseParts).
// Reproduce: go test -race -run 'StreamCloseContract/Session' ./pkg/providerutils/websocket/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "Session", func(t *testing.T) streamcontract.Subject {
		s := NewSession[provider.TranscriptionStreamPart](context.Background())
		go func() {
			defer s.CloseParts()
			<-s.Context().Done()
		}()
		return streamcontract.Subject{
			Next:    func() error { _, err := s.Next(); return err },
			Close:   s.Close,
			Err:     s.Err,
			Release: func() { _ = s.Close() },
		}
	})
}
