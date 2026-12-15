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
// is emitted without delay, as TS initialDelayInMs defaults to 0. See
// SimulateReadableStreamWithOptions for the initial delay and for skipping
// delays.
func SimulateReadableStream(chunks []provider.StreamChunk, perChunkDelay time.Duration) provider.TextStream {
	return SimulateReadableStreamWithOptions(SimulateReadableStreamOptions{Chunks: chunks, ChunkDelay: perChunkDelay})
}

// SimulateReadableStreamOptions configures SimulateReadableStreamWithOptions.
// Mirrors TS simulateReadableStream's options.
type SimulateReadableStreamOptions struct {
	// Chunks are emitted in order.
	Chunks []provider.StreamChunk
	// InitialDelay is waited before the first chunk (TS initialDelayInMs,
	// default 0).
	InitialDelay time.Duration
	// ChunkDelay is waited before every chunk after the first (TS
	// chunkDelayInMs, default 0).
	ChunkDelay time.Duration
	// SkipInitialDelay emits the first chunk without any wait (TS
	// initialDelayInMs: null); InitialDelay is ignored.
	SkipInitialDelay bool
	// SkipChunkDelay emits the chunks after the first without any wait (TS
	// chunkDelayInMs: null); ChunkDelay is ignored.
	SkipChunkDelay bool

	// internalDelay replaces the wait (TS _internal.delay). It is called
	// before each chunk with the delay, or nil when the delay is skipped.
	internalDelay func(d *time.Duration)
}

// SimulateReadableStreamWithOptions creates a text stream that emits the
// chunks with an optional initial delay and delay between chunks. Mirrors TS
// simulateReadableStream.
func SimulateReadableStreamWithOptions(opts SimulateReadableStreamOptions) provider.TextStream {
	copied := make([]provider.StreamChunk, len(opts.Chunks))
	copy(copied, opts.Chunks)
	return &simulatedReadableStream{chunks: copied, opts: opts, done: make(chan struct{})}
}

type simulatedReadableStream struct {
	chunks []provider.StreamChunk
	idx    int
	opts   SimulateReadableStreamOptions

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

// delayBeforeNext is the delay before the next chunk, nil when it is skipped.
func (s *simulatedReadableStream) delayBeforeNext() *time.Duration {
	if s.idx == 0 {
		if s.opts.SkipInitialDelay {
			return nil
		}
		return &s.opts.InitialDelay
	}
	if s.opts.SkipChunkDelay {
		return nil
	}
	return &s.opts.ChunkDelay
}

func (s *simulatedReadableStream) Next() (*provider.StreamChunk, error) {
	if s.closed() || s.idx >= len(s.chunks) {
		return nil, io.EOF
	}
	delay := s.delayBeforeNext()
	if s.opts.internalDelay != nil {
		s.opts.internalDelay(delay)
	} else if delay != nil && *delay > 0 {
		timer := time.NewTimer(*delay)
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
