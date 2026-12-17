package ai

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ruling 2 (2026-12-17, finding M2 of core-9): on abort the result accessors
// (Text, Steps, FinishReason, TotalUsage, Err) return without waiting for
// OnAbortEvent, as TS rejects the result promises with the reason without
// waiting for onAbort. The callback still runs exactly once.

// tsp9bOpenStream sends its chunks and then blocks until Close: the body
// stays open and does not react to the abort (TS ReadableStream with a
// cancel spy that never resolves).
type tsp9bOpenStream struct {
	chunks []provider.StreamChunk
	i      int
	closed chan struct{}
	once   sync.Once
	closes atomic.Int32
}

func (s *tsp9bOpenStream) Next() (*provider.StreamChunk, error) {
	if s.i < len(s.chunks) {
		c := s.chunks[s.i]
		s.i++
		return &c, nil
	}
	<-s.closed
	return nil, io.EOF
}
func (s *tsp9bOpenStream) Err() error { return nil }
func (s *tsp9bOpenStream) Close() error {
	s.closes.Add(1)
	s.once.Do(func() { close(s.closed) })
	return nil
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > abort signal > %s should reject on abort without waiting for callbacks or cancellation
//
// Go: the TS result promises rejecting is Err() returning the abort reason
// (the accessors return once the run has ended). The abort part's reason
// is the cause's Error() text ("manual abort"): a Go error has no JS name,
// so TS String(reason) "Error: manual abort" is not asserted. The
// ToolLoopAgent row runs
// through agent.ToolLoopAgent in pkg/agent and is not part of this unit.
func TestTSPortCore9b_StreamTextAbortDoesNotWaitForCallbacks(t *testing.T) {
	reason := errors.New("manual abort")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	stream := &tsp9bOpenStream{closed: make(chan struct{}), chunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
	}}
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return stream, nil
	}}
	outputReceived := make(chan struct{})
	var outputOnce sync.Once
	abortCallback := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(abortCallback) }) }
	defer release()
	var mu sync.Mutex
	var aborts []GenerateTextAbortEvent
	var onErrors, onEnds int
	r, err := StreamText(ctx, StreamTextOptions{
		Model: model, Prompt: "test-input",
		OnChunk: func(c provider.StreamChunk) {
			if c.Type == provider.ChunkTypeText {
				outputOnce.Do(func() { close(outputReceived) })
			}
		},
		OnAbortEvent: func(_ context.Context, e GenerateTextAbortEvent) {
			mu.Lock()
			aborts = append(aborts, e)
			mu.Unlock()
			<-abortCallback
		},
		OnError: func(context.Context, error) { mu.Lock(); onErrors++; mu.Unlock() },
		OnEndEvent: func(context.Context, OnFinishEvent) {
			mu.Lock()
			onEnds++
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var chunks []provider.StreamChunk
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		s := r.Stream()
		for {
			c, err := s.Next()
			if err != nil {
				return
			}
			chunks = append(chunks, *c)
		}
	}()
	watchdog := time.NewTimer(20 * time.Second)
	defer watchdog.Stop()
	select {
	case <-outputReceived:
	case <-watchdog.C:
		t.Fatal("watchdog: no text output")
	}
	cancel(reason)

	settled := make(chan error, 1)
	go func() { _ = r.Text(); _ = r.Steps(); _ = r.FinishReason(); _ = r.TotalUsage(); settled <- r.Err() }()
	select {
	case got := <-settled:
		if !errors.Is(got, reason) {
			t.Fatalf("Err() = %v, want the abort reason", got)
		}
	case <-watchdog.C:
		release()
		_ = stream.Close()
		t.Fatal("result accessors did not return while onAbort was still running")
	}
	release()
	select {
	case <-streamDone:
	case <-watchdog.C:
		t.Fatal("watchdog: full stream did not end")
	}
	if len(chunks) == 0 || chunks[len(chunks)-1].Type != provider.ChunkTypeAbort || chunks[len(chunks)-1].AbortReason != "manual abort" {
		t.Fatalf("last chunk = %+v, want abort with reason \"manual abort\"", chunks[len(chunks)-1:])
	}
	if n := stream.closes.Load(); n != 1 {
		t.Fatalf("provider stream closed %d times, want once", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(aborts) != 1 || len(aborts[0].Steps) != 0 || !errors.Is(aborts[0].Reason, reason) {
		t.Fatalf("onAbort = %+v, want once with steps [] and the reason", aborts)
	}
	if onErrors != 0 || onEnds != 0 {
		t.Fatalf("onError = %d, onEnd = %d; want neither called", onErrors, onEnds)
	}
}
