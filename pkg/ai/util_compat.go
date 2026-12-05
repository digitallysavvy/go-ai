package ai

import (
	"io"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/jsonparser"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// ParsePartialJSON parses potentially-incomplete JSON content.
func ParsePartialJSON(text string) jsonparser.ParseResult {
	return jsonparser.ParsePartialJSON(text)
}

// SimulateReadableStream creates a simple text stream from in-memory chunks.
// perChunkDelay is waited between chunks (TS chunkDelayInMs); the first chunk
// is emitted without delay, as TS initialDelayInMs defaults to 0.
func SimulateReadableStream(chunks []provider.StreamChunk, perChunkDelay time.Duration) provider.TextStream {
	copied := make([]provider.StreamChunk, len(chunks))
	copy(copied, chunks)
	return &simulatedReadableStream{chunks: copied, perChunkDelay: perChunkDelay, done: make(chan struct{})}
}

type simulatedReadableStream struct {
	chunks        []provider.StreamChunk
	idx           int
	perChunkDelay time.Duration

	// done is closed by Close, which may run on another goroutine while Next
	// waits out a chunk delay; idx is only touched by the goroutine in Next.
	done      chan struct{}
	closeOnce sync.Once
}

func (s *simulatedReadableStream) closed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *simulatedReadableStream) Next() (*provider.StreamChunk, error) {
	if s.closed() || s.idx >= len(s.chunks) {
		return nil, io.EOF
	}
	if s.idx > 0 && s.perChunkDelay > 0 {
		timer := time.NewTimer(s.perChunkDelay)
		select {
		case <-timer.C:
		case <-s.done:
			timer.Stop()
			return nil, io.EOF
		}
	}
	ch := s.chunks[s.idx]
	s.idx++
	return &ch, nil
}

func (s *simulatedReadableStream) Close() error {
	s.closeOnce.Do(func() { close(s.done) })
	return nil
}
func (s *simulatedReadableStream) Err() error { return nil }
