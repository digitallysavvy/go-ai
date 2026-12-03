package ai

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// cancelOnce is the shared Cancel state of the audio and text stream helpers:
// the first Cancel wins, ends the consumer's stream (a Next blocked on the
// producer is released with io.EOF, and Next after Cancel is io.EOF, as a TS
// ReadableStream read after cancel is done), and runs the producer callback
// once, outside any lock and contained: a callback that panics, calls
// runtime.Goexit or calls Cancel again must not crash the consumer's
// goroutine (the pipe that cancels on its failure path), skip the rest of
// that path or deadlock.
type cancelOnce struct {
	started atomic.Bool
	done    chan struct{}
}

func newCancelOnce() cancelOnce { return cancelOnce{done: make(chan struct{})} }

func (c *cancelOnce) cancel(onCancel func(error), reason error) {
	// Not a sync.Once: the callback may call Cancel again, which must
	// return at once instead of waiting for the first call.
	if !c.started.CompareAndSwap(false, true) {
		return
	}
	close(c.done)
	if onCancel != nil {
		runContained(func() { onCancel(reason) })
	}
}

func (c *cancelOnce) isCancelled() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// runContained runs f on its own goroutine and waits for it, so a panic or a
// runtime.Goexit in a caller-supplied function ends only that goroutine. The
// callbacks run here are error-path notifications: their failure is dropped.
func runContained(f func()) {
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer func() { _ = recover() }()
		f()
	}()
	<-finished
}

// chanAudioStream adapts a Go channel of raw audio chunks to
// provider.AudioStream.
type chanAudioStream struct {
	chunks   <-chan []byte
	onCancel func(error)
	cancelOnce
}

// NewChannelAudioStream creates a provider.AudioStream backed by a channel of
// raw audio chunks, for feeding live/incremental audio (e.g. a microphone) to
// ExperimentalStreamTranscribe / ExperimentalStreamTranslate.
//
// The producer should close chunks when there is no more audio; Next then
// returns io.EOF. onCancel, if non-nil, is invoked at most once when the
// consumer cancels the stream — e.g. because the model's DoStream setup
// failed, or the caller cancelled the result's FullStream — mirroring the TS
// SDK's `audio.cancel(reason)`.
func NewChannelAudioStream(chunks <-chan []byte, onCancel func(reason error)) provider.AudioStream {
	return &chanAudioStream{chunks: chunks, onCancel: onCancel, cancelOnce: newCancelOnce()}
}

func (s *chanAudioStream) Next(ctx context.Context) ([]byte, error) {
	if s.isCancelled() {
		return nil, io.EOF
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, io.EOF
	case chunk, ok := <-s.chunks:
		if !ok {
			return nil, io.EOF
		}
		return chunk, nil
	}
}

func (s *chanAudioStream) Cancel(reason error) { s.cancel(s.onCancel, reason) }

// readerAudioStream adapts an io.Reader to provider.AudioStream by reading
// fixed-size chunks.
type readerAudioStream struct {
	r         io.Reader
	chunkSize int
	cancelOnce

	// pending is the one read in flight: it runs on its own goroutine so Next
	// can honour ctx and Cancel while the reader blocks, and a read that
	// outlives a Next call is handed to the next one, not dropped.
	mu      sync.Mutex
	pending chan readerAudioResult
}

type readerAudioResult struct {
	data []byte
	err  error
}

// NewReaderAudioStream creates a provider.AudioStream that reads raw audio in
// chunkSize-byte chunks from r (e.g. an audio file or a pipe). chunkSize
// defaults to 4096 when <= 0. Cancel closes r when it implements io.Closer; a
// reader that does not (and blocks) keeps one goroutine until its Read
// returns.
func NewReaderAudioStream(r io.Reader, chunkSize int) provider.AudioStream {
	if chunkSize <= 0 {
		chunkSize = 4096
	}
	return &readerAudioStream{r: r, chunkSize: chunkSize, cancelOnce: newCancelOnce()}
}

func (s *readerAudioStream) Next(ctx context.Context) ([]byte, error) {
	if s.isCancelled() {
		return nil, io.EOF
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.pending == nil {
		ch := make(chan readerAudioResult, 1)
		s.pending = ch
		go s.read(ch)
	}
	ch := s.pending
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, io.EOF
	case res := <-ch:
		s.mu.Lock()
		if s.pending == ch {
			s.pending = nil
		}
		s.mu.Unlock()
		if s.isCancelled() {
			// A read cut by the consumer's own Cancel (it closed the reader)
			// is the end of the stream, not a read failure.
			return nil, io.EOF
		}
		if len(res.data) > 0 {
			return res.data, nil
		}
		if res.err != nil {
			return nil, res.err
		}
		return nil, io.EOF
	}
}

// read is one read of the source. A reader that panics or exits the
// goroutine fails the read instead of crashing the process.
func (s *readerAudioStream) read(out chan<- readerAudioResult) {
	var res readerAudioResult
	completed := false
	defer func() {
		if !completed {
			if r := recover(); r != nil {
				res = readerAudioResult{err: cycleguard.Errorf("audio reader panicked: %v", r)}
			} else {
				res = readerAudioResult{err: errors.New("audio reader ended its goroutine")}
			}
		}
		out <- res
	}()
	buf := make([]byte, s.chunkSize)
	n, err := s.r.Read(buf)
	res = readerAudioResult{data: buf[:n], err: err}
	completed = true
}

func (s *readerAudioStream) Cancel(reason error) {
	s.cancel(func(error) {
		if closer, ok := s.r.(io.Closer); ok {
			_ = closer.Close()
		}
	}, reason)
}
