package providerutils

import (
	"errors"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// contractBlockingStream is a provider.TextStream that blocks in Next until
// Close, like a stream waiting on a quiet connection. It is local because
// pkg/providerutils/streaming imports this package.
type contractBlockingStream struct {
	closed chan struct{}
	once   sync.Once
}

func (s *contractBlockingStream) Next() (*provider.StreamChunk, error) {
	<-s.closed
	return nil, errors.New("closed")
}
func (s *contractBlockingStream) Err() error { return nil }
func (s *contractBlockingStream) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over responseHeadersStream. Reproduce with
// go test -race -run 'StreamCloseContract/responseHeadersStream' ./pkg/providerutils/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "responseHeadersStream", func(t *testing.T) streamcontract.Subject {
		inner := &contractBlockingStream{closed: make(chan struct{})}
		s := &responseHeadersStream{inner: inner}
		return streamcontract.Subject{
			Next:    func() error { _, err := s.Next(); return err },
			Close:   s.Close,
			Err:     s.Err,
			Release: func() { _ = inner.Close() },
		}
	})
}
