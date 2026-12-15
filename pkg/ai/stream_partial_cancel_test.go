package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"runtime"
	"runtime/pprof"
	"strings"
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
//
// No timing is involved. The first evaluation of stop (made under the log's
// lock) starts the watcher and then waits, by looking at the goroutine stacks,
// until the watcher either has returned from wake (the bug: it did not take
// the lock) or is blocked on the lock inside wake (the fix). Both outcomes are
// reached whatever the machine's speed; the 10 s limits only end a run that
// cannot get there.
func TestPartialLogWakeIsNotLost(t *testing.T) {
	l := newPartialLog()
	var closed bool
	var calls int
	wakeReturned := make(chan struct{})
	label := fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano())
	stop := func() bool {
		calls++
		if calls > 1 {
			return closed
		}
		go pprof.Do(context.Background(), pprof.Labels("partiallogwake", label), func(context.Context) {
			closed = true // read again by stop() under l.mu: ordered by wake's lock
			l.wake()
			close(wakeReturned)
		})
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-wakeReturned:
				// wake returned while next holds the lock: it broadcast
				// without the lock, before next could wait.
				return false
			default:
			}
			if watcherBlockedInWake(label) {
				return false // the watcher waits for the lock: it takes it
			}
			runtime.Gosched()
		}
		return false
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
	case <-time.After(10 * time.Second):
		t.Fatal("next missed the wake-up")
	}
}

// A reader's cancel that lands after the step loop published its last partial
// but before the run is Done (here: while the stream-finish part is handed to
// OnChunk, which runs after the last publication and before the status
// becomes Done) cuts nothing short: the other loop still ends with the full
// sequence and no ErrResultClosedByReader. The seam is the caller's OnChunk
// (it runs on the producer, so the cancel and the close it causes are ordered
// before the rest of the run).
func TestAllPartialOutputsNoErrorForCancelBetweenLastPublicationAndDone(t *testing.T) {
	resultCh := make(chan *StreamTextResult, 1)
	aFirst, bFirst := make(chan struct{}), make(chan struct{})
	actx, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	var once sync.Once
	handlerErr := make(chan string, 1)
	onChunk := func(c provider.StreamChunk) {
		if c.Type != provider.ChunkTypeStreamFinish {
			return
		}
		once.Do(func() {
			r := <-resultCh
			for _, ch := range []chan struct{}{aFirst, bFirst} {
				select {
				case <-ch:
				case <-time.After(10 * time.Second):
					handlerErr <- "a reader got no value"
					return
				}
			}
			cancelA()
			select {
			case <-r.closedSignal():
			case <-time.After(10 * time.Second):
				handlerErr <- "the cancel did not close the result"
			}
		})
	}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep(r87cstreambSixDeltas...)), Prompt: "p", Output: r87cstreambValueOutput(), OnChunk: onChunk, OnError: func(context.Context, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	read := func(ctx context.Context, first chan struct{}) (string, error) {
		seq := []interface{}{}
		var last error
		for v, err := range r.AllPartialOutputs(ctx) {
			if err != nil {
				last = err
				continue
			}
			if len(seq) == 0 {
				close(first)
			}
			seq = append(seq, v)
		}
		return r71streamJSON(t, seq), last
	}
	aDone := make(chan error, 1)
	go func() { _, e := read(actx, aFirst); aDone <- e }()
	bDone := make(chan struct{})
	var bSeq string
	var bErr error
	go func() { bSeq, bErr = read(context.Background(), bFirst); close(bDone) }()
	resultCh <- r
	select {
	case <-bDone:
	case <-time.After(20 * time.Second):
		t.Fatal("the second reader did not end")
	}
	if e := <-aDone; !errors.Is(e, context.Canceled) {
		t.Errorf("the cancelled reader ended with %v, want context.Canceled", e)
	}
	select {
	case msg := <-handlerErr:
		t.Fatal(msg)
	default:
	}
	if bErr != nil {
		t.Errorf("reader after a cancel that came after the last publication ended with %v, want nil", bErr)
	}
	if bSeq != r2ObjectSeq {
		t.Errorf("sequence = %s, want %s", bSeq, r2ObjectSeq)
	}
}

// watcherBlockedInWake reports whether the goroutine carrying the pprof label
// partiallogwake=label is blocked on a mutex inside partialLog.wake. Only that
// goroutine's own record is read (the profile is grouped per stack and
// labelled, and is not truncated), so other tests' goroutines, however many,
// neither hide it nor imitate it.
func watcherBlockedInWake(label string) bool {
	var sb strings.Builder
	if err := pprof.Lookup("goroutine").WriteTo(&sb, 1); err != nil {
		return false
	}
	want := fmt.Sprintf("# labels: {%q:%q}", "partiallogwake", label)
	for _, rec := range strings.Split(sb.String(), "\n\n") {
		if !strings.Contains(rec, want) {
			continue
		}
		if strings.Contains(rec, "partialLog).wake") && (strings.Contains(rec, "sync.(*Mutex).Lock") || strings.Contains(rec, "sync.runtime_SemacquireMutex") || strings.Contains(rec, "sync.(*Mutex).lockSlow")) {
			return true
		}
	}
	return false
}
