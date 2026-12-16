//go:build tsportred

package ai

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Red under tsportred (reported, not fixed): ToUIMessageStream never calls
// Close on the TextStream it was given, where TS toUIMessageStream releases the
// source reader lock after completion and after cancellation. result.uiStream()
// shares the stream with the StreamTextResult, so closing it in the converter
// changes the ownership convention (an API decision, see the report).

// tsPortV060CoreClosingStream counts Close calls of a source stream. The TS
// cases assert that the source reader's lock is released; the Go source is a
// TextStream and releasing it is Close.
type tsPortV060CoreClosingStream struct {
	provider.TextStream
	closed atomic.Int32
}

func (s *tsPortV060CoreClosingStream) Close() error {
	s.closed.Add(1)
	return s.TextStream.Close()
}

// Go: the lock release is Close on the source stream, called after the stream
// completed (an empty source here, as in TS).
// TS: packages/ai/src/ui-message-stream/to-ui-message-stream.test.ts :: toUIMessageStream > releases the source reader lock after completion
func TestTSPortV060CoreToUIStreamReleasesSourceAfterCompletion(t *testing.T) {
	src := &tsPortV060CoreClosingStream{TextStream: testutil.NewMockTextStream(nil)}
	chunks, errs := ToUIMessageStream(context.Background(), src, UIMessageStreamResultOptions{})
	for range chunks {
	}
	for range errs {
	}
	if src.closed.Load() < 1 {
		t.Fatal("the source stream was not closed after completion")
	}
}

// tsPortV060CoreBlockedStream returns one start part, then blocks in Next until
// it is closed.
type tsPortV060CoreBlockedStream struct {
	ctx     context.Context
	sent    atomic.Bool
	release chan struct{}
	once    sync.Once
	closed  atomic.Int32
}

func (s *tsPortV060CoreBlockedStream) Next() (*provider.StreamChunk, error) {
	if s.sent.CompareAndSwap(false, true) {
		return &provider.StreamChunk{Type: provider.ChunkTypeStart}, nil
	}
	select {
	case <-s.release:
	case <-s.ctx.Done():
	}
	return nil, io.EOF
}

func (s *tsPortV060CoreBlockedStream) Close() error {
	s.closed.Add(1)
	s.once.Do(func() { close(s.release) })
	return nil
}

func (s *tsPortV060CoreBlockedStream) Err() error { return nil }

// Go: the consumer cancels through the stream's context; the source is released
// by Close, and onEnd reports the cancellation once.
// TS: packages/ai/src/ui-message-stream/to-ui-message-stream.test.ts :: toUIMessageStream > releases the source reader lock after cancellation
func TestTSPortV060CoreToUIStreamReleasesSourceAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &tsPortV060CoreBlockedStream{ctx: ctx, release: make(chan struct{})}
	defer func() { _ = src.Close() }()
	var ends r71streamCalls
	chunks, errs := ToUIMessageStream(ctx, src, UIMessageStreamResultOptions{OnEnd: ends.record})
	if first := <-chunks; first["type"] != "start" {
		t.Fatalf("first = %v", first)
	}
	cancel()
	done := make(chan struct{})
	go func() {
		for range chunks {
		}
		for range errs {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the stream did not end after the cancel")
	}
	deadline := time.After(10 * time.Second)
	for src.closed.Load() < 1 {
		select {
		case <-deadline:
			t.Fatal("the source stream was not closed after the cancel")
		case <-time.After(5 * time.Millisecond):
		}
	}
	events := ends.all()
	if len(events) != 1 {
		t.Fatalf("onEnd calls = %d, want 1", len(events))
	}
	if events[0]["isAborted"] != false || events[0]["isCancelled"] != true {
		t.Fatalf("onEnd = %v", events[0])
	}
	if outcome, _ := events[0]["outcome"].(map[string]interface{}); outcome["status"] != "unknown" {
		t.Fatalf("outcome = %v", outcome)
	}
}
