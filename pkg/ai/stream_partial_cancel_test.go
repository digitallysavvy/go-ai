package ai

import (
	"context"
	"errors"
	"io"
	"iter"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r3Gated is a model stream the test feeds by hand.
type r3Gated struct {
	ch     chan provider.StreamChunk
	closed chan struct{}
	once   sync.Once
}

func newR3Gated() *r3Gated {
	return &r3Gated{ch: make(chan provider.StreamChunk, 100), closed: make(chan struct{})}
}

func (g *r3Gated) Next() (*provider.StreamChunk, error) {
	select {
	case c, ok := <-g.ch:
		if !ok {
			return nil, io.EOF
		}
		return &c, nil
	case <-g.closed:
		return nil, io.EOF
	}
}
func (g *r3Gated) Err() error   { return nil }
func (g *r3Gated) Close() error { g.once.Do(func() { close(g.closed) }); return nil }

// When the shared result is closed because another reader's ctx was cancelled
// before the stream ended, a live reader ends with ErrResultClosedByReader, not
// silently with a truncated sequence. AllElements and AllPartialOutputs share
// the code (rangeElements), so each gets the test.
func TestIteratorsReportResultClosedByAnotherReadersCancel(t *testing.T) {
	output := r87cstreambArrayOutput()
	cases := []struct {
		name string
		seq  func(ctx context.Context, r *StreamTextResult) iter.Seq2[any, error]
	}{
		{"AllPartialOutputs", func(ctx context.Context, r *StreamTextResult) iter.Seq2[any, error] { return r.AllPartialOutputs(ctx) }},
		{"AllElementsWithOutput", func(ctx context.Context, r *StreamTextResult) iter.Seq2[any, error] {
			return func(yield func(any, error) bool) {
				for e, err := range AllElementsWithOutput(ctx, r, output) {
					if !yield(e.Element, err) {
						return
					}
				}
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newR3Gated()
			model := &testutil.MockLanguageModel{ProviderName: "p", ModelName: "m", DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return g, nil }}
			r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p", Output: output, OnError: func(context.Context, error) {}})
			if err != nil {
				t.Fatal(err)
			}
			bGot := make(chan struct{}, 10)
			bErr := make(chan error, 1)
			go func() {
				var last error
				for _, err := range tc.seq(context.Background(), r) {
					if err != nil {
						last = err
						continue
					}
					bGot <- struct{}{}
				}
				bErr <- last
			}()
			aGot := make(chan struct{}, 10)
			actx, cancel := context.WithCancel(context.Background())
			aDone := make(chan struct{})
			go func() {
				defer close(aDone)
				for _, err := range tc.seq(actx, r) {
					if err == nil {
						aGot <- struct{}{}
					}
				}
			}()
			g.ch <- provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "1"}
			g.ch <- provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: `{"elements":[{"content":"a"},`}
			g.ch <- provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: `{"content":"b`}
			for _, ch := range []chan struct{}{aGot, bGot} {
				select {
				case <-ch:
				case <-time.After(5 * time.Second):
					t.Fatal("a reader got no value")
				}
			}
			cancel()
			select {
			case <-aDone:
			case <-time.After(5 * time.Second):
				t.Fatal("the cancelled reader did not end")
			}
			select {
			case err := <-bErr:
				if !errors.Is(err, ErrResultClosedByReader) {
					t.Errorf("live reader ended with %v, want ErrResultClosedByReader", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the live reader did not end")
			}
		})
	}
}

// A finished stream is not truncated by a later cancel: readers keep the full
// sequence and no error.
func TestAllPartialOutputsNoErrorWhenCancelCameAfterTheEnd(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep(r87cstreambSixDeltas...)), Prompt: "p", Output: r87cstreambValueOutput()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	for range r.AllPartialOutputs(ctx) {
		if n++; n == 2 {
			cancel()
		}
	}
	if got := r2Sequence(t, r); got != r2ObjectSeq {
		t.Errorf("sequence after a cancel that came after the end = %s", got)
	}
}

// The close watcher broadcasts while the reader may be between evaluating stop
// and waiting. stop is the state the broadcast announces and it changes
// outside the log's lock, so wake must broadcast under the lock: with an
// unlocked broadcast the wake-up below is lost and next never returns.
func TestPartialLogWakeIsNotLost(t *testing.T) {
	l := newPartialLog()
	var closed bool
	var calls int
	stop := func() bool {
		calls++
		if calls == 1 {
			// First evaluation: not closed yet. The watcher closes and wakes
			// while this goroutine still holds the log lock, before Wait.
			go func() {
				closed = true // read again by stop() under l.mu: ordered by wake's lock
				l.wake()
			}()
			time.Sleep(100 * time.Millisecond)
			return false
		}
		return closed
	}
	done := make(chan struct{})
	go func() {
		_, ok, _ := l.next(0, stop)
		if ok {
			t.Error("next returned a value")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("next missed the wake-up")
	}
}
