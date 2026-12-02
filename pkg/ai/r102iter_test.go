package ai

import (
	"context"
	"errors"
	"io"
	"iter"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r102iterGateModel is iterGateModel that also reports the provider stream it
// handed out, so a test can see whether the provider connection was closed.
func r102iterGateModel(elements bool) (*testutil.MockLanguageModel, <-chan struct{}, chan struct{}) {
	return r102iterGateModelAt(elements, nil)
}

// r102iterGateModelAt calls atGate when the provider stream first waits at the
// gate, so a test can act once the consumer is blocked there.
func r102iterGateModelAt(elements bool, atGate func()) (*testutil.MockLanguageModel, <-chan struct{}, chan struct{}) {
	release := make(chan struct{})
	closed := make(chan struct{})
	var once sync.Once
	chunks := append(iterTextChunks("a"), iterFinish())
	if elements {
		chunks = append(iterTextChunks(`{"elements":["a","b"`, `]}`), iterFinish())
	}
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			s := &iterGateStream{chunks: chunks, release: release, closed: make(chan struct{}), atGate: atGate}
			go func() {
				<-s.closed
				once.Do(func() { close(closed) })
			}()
			return s, nil
		},
	}
	return model, closed, release
}

func r102iterWaitClosed(t *testing.T, closed <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: the provider stream was not closed", what)
	}
}

// A break out of AllElementsSingleConsumer must release the producer and the
// provider connection, as a break out of the single-consumer AllChunks does:
// the claim is the only consumer, nothing else can read or close it.
func TestR102iterAllElementsSingleConsumerBreakReleasesProvider(t *testing.T) {
	model, closed, release := r102iterGateModel(true)
	defer close(release)
	res := startSingle(t, model)
	base := runtime.NumGoroutine()
	for range AllElementsSingleConsumer(context.Background(), res, ElementStreamOptions[string]{ElementSchema: iterElemSchema}) {
		break
	}
	r102iterWaitClosed(t, closed, "AllElementsSingleConsumer break")
	waitIterGoroutines(t, base)
}

func TestR102iterAllElementsSingleConsumerErrorAndCancelRelease(t *testing.T) {
	t.Run("context cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		// Cancel once the provider stream is at the gate and the consumer is
		// parked waiting for the next chunk, not after a delay.
		atGate := make(chan struct{})
		model, closed, release := r102iterGateModelAt(true, func() { close(atGate) })
		defer close(release)
		res := startSingle(t, model)
		go func() {
			<-atGate
			r113sleepsWaitBlocked(t, "chunkBufferReader).nextUnless", 1)
			cancel()
		}()
		for range AllElementsSingleConsumer(ctx, res, ElementStreamOptions[string]{ElementSchema: iterElemSchema}) {
		}
		r102iterWaitClosed(t, closed, "cancelled ctx")
	})
	t.Run("maxItems error", func(t *testing.T) {
		res := startSingle(t, iterElemModel())
		one := 1
		var gotErr error
		for _, err := range AllElementsSingleConsumer(context.Background(), res, ElementStreamOptions[string]{ElementSchema: iterElemSchema, MaxItems: &one}) {
			if err != nil {
				gotErr = err
			}
		}
		if gotErr == nil {
			t.Fatal("want the maxItems error")
		}
		// Closed: the claim is spent and the generation is released.
		select {
		case <-res.r.closedSignal():
		default:
			t.Error("result still open after the iterator ended with an error")
		}
	})
}

// Break out of the single-consumer AllChunks with no Close call.
func TestR102iterSingleConsumerBreakWithoutCloseReleasesProvider(t *testing.T) {
	model, closed, release := r102iterGateModel(false)
	defer close(release)
	res := startSingle(t, model)
	base := runtime.NumGoroutine()
	for range res.AllChunks(context.Background()) {
		break
	}
	r102iterWaitClosed(t, closed, "AllChunks break")
	waitIterGoroutines(t, base)
}

// A panic in the loop body must still close the stream and stop every
// goroutine, for every iterator.
func TestR102iterPanicInLoopBodyReleases(t *testing.T) {
	boom := "loop body panic"
	run := func(t *testing.T, body func()) {
		t.Helper()
		defer func() {
			if r := recover(); r != boom {
				t.Fatalf("recovered %v, want the loop body panic", r)
			}
		}()
		body()
	}
	t.Run("StreamChunks", func(t *testing.T) {
		s := &iterStream{chunks: iterTextChunks("a", "b")}
		run(t, func() {
			for range StreamChunks(s) {
				panic(boom)
			}
		})
		if s.closes.Load() != 1 {
			t.Errorf("closes = %d, want 1", s.closes.Load())
		}
	})
	t.Run("StreamTextDeltas", func(t *testing.T) {
		s := &iterStream{chunks: iterTextChunks("a", "b")}
		run(t, func() {
			for range StreamTextDeltas(s) {
				panic(boom)
			}
		})
		if s.closes.Load() != 1 {
			t.Errorf("closes = %d, want 1", s.closes.Load())
		}
	})
	t.Run("AllChunks", func(t *testing.T) {
		res := startIter(t, iterModel("a", "b"))
		base := runtime.NumGoroutine()
		run(t, func() {
			for range res.AllChunks(context.Background()) {
				panic(boom)
			}
		})
		_, _ = res.ReadAll()
		waitIterGoroutines(t, base)
	})
	t.Run("single AllChunks", func(t *testing.T) {
		model, closed, release := r102iterGateModel(false)
		defer close(release)
		res := startSingle(t, model)
		run(t, func() {
			for range res.TextDeltas(context.Background()) {
				panic(boom)
			}
		})
		r102iterWaitClosed(t, closed, "panic in single-consumer loop")
	})
	t.Run("AllElements", func(t *testing.T) {
		res := startIter(t, iterElemModel())
		base := runtime.NumGoroutine()
		run(t, func() {
			for range AllElements(context.Background(), res, ElementStreamOptions[string]{ElementSchema: iterElemSchema}) {
				panic(boom)
			}
		})
		_, _ = res.ReadAll()
		waitIterGoroutines(t, base)
	})
	t.Run("AllElementsSingleConsumer", func(t *testing.T) {
		model, closed, release := r102iterGateModel(true)
		defer close(release)
		res := startSingle(t, model)
		run(t, func() {
			for range AllElementsSingleConsumer(context.Background(), res, ElementStreamOptions[string]{ElementSchema: iterElemSchema}) {
				panic(boom)
			}
		})
		r102iterWaitClosed(t, closed, "panic in single-consumer element loop")
	})
}

// Iterators that are obtained and never ranged start nothing and claim
// nothing.
func TestR102iterNeverRangedStartsNothing(t *testing.T) {
	res := startIter(t, iterModel("a"))
	single := startSingle(t, iterModel("a"))
	_, _ = res.ReadAll()
	base := runtime.NumGoroutine()
	for i := 0; i < 50; i++ {
		_ = res.AllChunks(context.Background())
		_ = res.TextDeltas(context.Background())
		_ = single.AllChunks(context.Background())
		_ = single.TextDeltas(context.Background())
		_ = AllElements(context.Background(), res, ElementStreamOptions[string]{ElementSchema: iterElemSchema})
		_ = AllElementsSingleConsumer(context.Background(), single, ElementStreamOptions[string]{ElementSchema: iterElemSchema})
		_ = StreamChunks(&iterStream{})
	}
	if n := runtime.NumGoroutine(); n > base {
		t.Errorf("goroutines = %d, baseline %d", n, base)
	}
	// Nothing was claimed.
	if err := single.ConsumeStream(); err != nil {
		t.Errorf("ConsumeStream after unranged iterators: %v", err)
	}
}

// Two goroutines range one iterator value, with a nil context (the iterator
// defaults it): no data race on the iterator's captured state.
func TestR102iterConcurrentRangeSameIteratorValue(t *testing.T) {
	res := startIter(t, iterModel("a", "b", "c", "d"))
	//nolint:staticcheck // nil context is defaulted by the iterator, on purpose
	seq := res.AllChunks(nil)
	var wg sync.WaitGroup
	var total atomic.Int32
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, err := range seq {
				if err != nil {
					t.Error(err)
				}
				total.Add(1)
			}
		}()
	}
	wg.Wait()
	// The shared cursor hands each chunk to exactly one reader.
	if want := int32(iterTotalChunks(t, iterModel("a", "b", "c", "d"))); total.Load() != want {
		t.Errorf("chunks delivered = %d, want %d", total.Load(), want)
	}
	// The same for elements with a nil context.
	eres := startIter(t, iterElemModel())
	//nolint:staticcheck // nil context is defaulted by the iterator, on purpose
	eseq := AllElements(nil, eres, ElementStreamOptions[string]{ElementSchema: iterElemSchema})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range eseq {
			}
		}()
	}
	wg.Wait()
}

// r102iterNoYieldAfterFalse ranges seq by hand and fails when yield is called
// again after it returned false (a runtime panic in a range loop).
func r102iterNoYieldAfterFalse[V any](t *testing.T, name string, mk func() iter.Seq2[V, error], stopAt int) {
	t.Helper()
	seq := mk()
	n := 0
	stopped := false
	seq(func(V, error) bool {
		if stopped {
			t.Errorf("%s: yield called after it returned false (stopAt %d)", name, stopAt)
		}
		n++
		if n == stopAt {
			stopped = true
			return false
		}
		return true
	})
}

func TestR102iterNoYieldAfterFalse(t *testing.T) {
	boom := errors.New("boom")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	elems := ElementStreamOptions[string]{ElementSchema: iterElemSchema}
	for stopAt := 1; stopAt <= 4; stopAt++ {
		r102iterNoYieldAfterFalse(t, "StreamChunks", func() iter.Seq2[*provider.StreamChunk, error] {
			return StreamChunks(&iterStream{chunks: iterTextChunks("a"), err: boom})
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "StreamTextDeltas", func() iter.Seq2[string, error] {
			return StreamTextDeltas(&iterStream{chunks: iterTextChunks("a", "b"), err: boom})
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "StreamChunks nil", func() iter.Seq2[*provider.StreamChunk, error] { return StreamChunks(nil) }, stopAt)
		r102iterNoYieldAfterFalse(t, "AllChunks", func() iter.Seq2[*provider.StreamChunk, error] {
			return startIter(t, iterModel("a", "b")).AllChunks(context.Background())
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "AllChunks cancelled", func() iter.Seq2[*provider.StreamChunk, error] {
			return startIter(t, iterModel("a", "b")).AllChunks(cancelled)
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "TextDeltas cancelled", func() iter.Seq2[string, error] {
			return startIter(t, iterModel("a", "b")).TextDeltas(cancelled)
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "single AllChunks", func() iter.Seq2[*provider.StreamChunk, error] {
			return startSingle(t, iterModel("a", "b")).AllChunks(context.Background())
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "single AllChunks cancelled", func() iter.Seq2[*provider.StreamChunk, error] {
			return startSingle(t, iterModel("a", "b")).AllChunks(cancelled)
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "single claimed", func() iter.Seq2[*provider.StreamChunk, error] {
			s := startSingle(t, iterModel("a"))
			_ = s.ConsumeStream()
			return s.AllChunks(context.Background())
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "AllElements", func() iter.Seq2[ElementStreamResult[string], error] {
			return AllElements(context.Background(), startIter(t, iterElemModel()), elems)
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "AllElements cancelled", func() iter.Seq2[ElementStreamResult[string], error] {
			return AllElements(cancelled, startIter(t, iterElemModel()), elems)
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "AllElements maxItems", func() iter.Seq2[ElementStreamResult[string], error] {
			one := 1
			return AllElements(context.Background(), startIter(t, iterElemModel()), ElementStreamOptions[string]{ElementSchema: iterElemSchema, MaxItems: &one})
		}, stopAt)
		r102iterNoYieldAfterFalse(t, "AllElementsSingleConsumer", func() iter.Seq2[ElementStreamResult[string], error] {
			return AllElementsSingleConsumer(context.Background(), startSingle(t, iterElemModel()), elems)
		}, stopAt)
	}
}

// A break after an error element: ranging stops, the stream closes once.
func TestR102iterBreakAfterError(t *testing.T) {
	boom := errors.New("boom")
	s := &iterStream{chunks: iterTextChunks("a"), err: boom}
	var got error
	for _, err := range StreamChunks(s) {
		if err != nil {
			got = err
			break
		}
	}
	if !errors.Is(got, boom) || s.closes.Load() != 1 {
		t.Errorf("err = %v, closes = %d", got, s.closes.Load())
	}
}

// Close returning an error does not change what the loop yields.
type r102iterCloseErrStream struct{ iterStream }

func (s *r102iterCloseErrStream) Close() error { s.closes.Add(1); return errors.New("close failed") }

func TestR102iterCloseErrorIsDiscarded(t *testing.T) {
	s := &r102iterCloseErrStream{iterStream{chunks: iterTextChunks("a")}}
	n := 0
	for _, err := range StreamChunks(s) {
		if err != nil {
			t.Fatalf("unexpected error %v", err)
		}
		n++
	}
	if n != len(s.chunks) || s.closes.Load() != 1 {
		t.Errorf("n = %d, closes = %d", n, s.closes.Load())
	}
}

// A stream that returns io.EOF wrapped, and one that returns a chunk together
// with an error, end the loop; the chunk that came with the error is not
// delivered (the stream contract returns a chunk or an error).
type r102iterBothStream struct {
	closes atomic.Int32
	done   bool
}

func (s *r102iterBothStream) Next() (*provider.StreamChunk, error) {
	if s.done {
		return nil, io.EOF
	}
	s.done = true
	return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, errors.New("with chunk")
}
func (s *r102iterBothStream) Err() error   { return nil }
func (s *r102iterBothStream) Close() error { s.closes.Add(1); return nil }

func TestR102iterChunkAndErrorTogether(t *testing.T) {
	s := &r102iterBothStream{}
	var errs []error
	n := 0
	for c, err := range StreamChunks(s) {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		n++
		_ = c
	}
	if len(errs) != 1 || n != 0 || s.closes.Load() != 1 {
		t.Errorf("errs = %v, chunks = %d, closes = %d", errs, n, s.closes.Load())
	}
}

// The shared-cursor iterator with a context cancelled after the stream ended
// is a clean end; cancelled while blocked is ctx.Err once.
func TestR102iterCancelAfterEnd(t *testing.T) {
	res := startIter(t, iterModel("a"))
	ctx, cancel := context.WithCancel(context.Background())
	var texts []string
	for s, err := range res.TextDeltas(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		texts = append(texts, s)
	}
	cancel()
	if !reflect.DeepEqual(texts, []string{"a"}) {
		t.Errorf("texts = %v", texts)
	}
}

// The caller closing the result from inside the loop ends the loop: the
// cancellation Close causes is not an error to report, whichever of the
// iterator and the generation's own end reaches the shared buffer first.
func TestR102iterResultCloseInsideLoopIsNotAnError(t *testing.T) {
	for i := 0; i < 300; i++ {
		release := make(chan struct{})
		res := startIter(t, iterGateModel(release))
		n := 0
		for _, err := range res.AllChunks(context.Background()) {
			if err != nil {
				t.Fatalf("iteration %d: error after the caller closed the result: %v", i, err)
			}
			if n++; n == 2 {
				_ = res.Close()
			}
		}
		close(release)
		_, _ = res.ReadAll()
	}
}

func TestR102iterSingleConsumerCloseInsideLoopIsNotAnError(t *testing.T) {
	for i := 0; i < 300; i++ {
		release := make(chan struct{})
		res := startSingle(t, iterGateModel(release))
		n := 0
		for _, err := range res.AllChunks(context.Background()) {
			if err != nil {
				t.Fatalf("iteration %d: error after the caller closed the result: %v", i, err)
			}
			if n++; n == 2 {
				_ = res.Close()
			}
		}
		close(release)
	}
}

func TestR102iterElementsResultCloseInsideLoopIsNotAnError(t *testing.T) {
	for i := 0; i < 300; i++ {
		model, _, release := r102iterGateModel(true)
		res := startIter(t, model)
		n := 0
		for _, err := range AllElements(context.Background(), res, ElementStreamOptions[string]{ElementSchema: iterElemSchema}) {
			if err != nil {
				t.Fatalf("iteration %d: error after the caller closed the result: %v", i, err)
			}
			if n++; n == 1 {
				_ = res.Close()
			}
		}
		close(release)
		_, _ = res.ReadAll()
	}
}
