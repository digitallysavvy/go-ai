package ai

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r117c2respBlockingText yields one text chunk, then blocks until closed.
type r117c2respBlockingText struct {
	mu     sync.Mutex
	n      int
	closed chan struct{}
	once   sync.Once
}

func (s *r117c2respBlockingText) Next() (*provider.StreamChunk, error) {
	s.mu.Lock()
	n := s.n
	s.n++
	s.mu.Unlock()
	if n == 0 {
		return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "a"}, nil
	}
	<-s.closed
	return nil, io.EOF
}
func (s *r117c2respBlockingText) Err() error { return nil }
func (s *r117c2respBlockingText) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// TestR117core2respTextResponseCancelReleasesBlockedWriter: the body of
// CreateTextStreamResponseFromStream is an unbuffered pipe. Once the writer
// goroutine has a chunk, it blocks in the pipe write until the body is read
// or closed; cancelling ctx (the documented "client went away" signal) left
// it blocked, holding the stream open. Found from the intermittent
// TestR116SweepLifecycle3SingleConsumer/{error,stall}/response-abandoned/close
// (the leftover goroutine sits in io.(*pipe).write under
// PipeTextStreamToWriter): the cell fails whenever the writer took a chunk
// before the cell's Close.
func TestR117core2respTextResponseCancelReleasesBlockedWriter(t *testing.T) {
	src := &r117c2respBlockingText{closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	resp, err := CreateTextStreamResponseFromStream(ctx, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	// the writer has taken the chunk once it asks for the next one, or is
	// blocked in the pipe write before that: wait for the first Next
	for {
		src.mu.Lock()
		n := src.n
		src.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-src.closed:
	case <-time.After(10 * time.Second): // hang net, not a speed assertion
		t.Fatal("ctx cancelled with the body unread: the writer goroutine is still blocked and the stream was never closed")
	}
}

// The same shape for the UI message stream response (SSE body over a pipe):
// after ctx is cancelled and the result closed, with the body never read,
// no goroutine started by the call is left.
func TestR117core2respUIResponseCancelReleasesBlockedWriter(t *testing.T) {
	src := &r117c2respBlockingText{closed: make(chan struct{})}
	model := &testutil.MockLanguageModel{DoStreamFunc: func(c context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		return src, nil
	}}
	snap := gosnap.Take()
	ctx, cancel := context.WithCancel(context.Background())
	res, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := CreateUIMessageStreamResponseWithInit(ctx, res, nil)
	if err != nil {
		t.Fatal(err)
	}
	for {
		src.mu.Lock()
		n := src.n
		src.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	_ = res.Close()
	defer func() { _ = resp.Body.Close() }()
	snap.Settled(t)
}
