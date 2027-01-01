package workflow

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/workflow/src/model-call-timeouts.test.ts. TS tests the
// createModelCallTimeouts helper object and readUntilAborted; Go has neither
// as an API, so every test drives one model call of a WorkflowAgent in a
// testing/synctest bubble and reads the context that the model call receives
// (TS reads the merged abort signal) at the same fake times as the TS fake
// timers. The scheduled model is the one of ts_port_wf3_timeout_contract_test.go.

// wf3mctRun is a workflow stream running in the bubble.
type wf3mctRun struct {
	model *portcarrywfScheduledModel
	done  chan struct{}
	res   *WorkflowStreamResult
	parts *tsp9bWritable
	mu    sync.Mutex
	err   error
}

// wf3mctStart starts one workflow stream on the scripted segments.
func wf3mctStart(t *testing.T, ctx context.Context, segs []portcarrywfSegment, timeout *ai.TimeoutConfig) *wf3mctRun {
	t.Helper()
	r := &wf3mctRun{model: wf3tmoModel(wf3tmoConst(segs), true), done: make(chan struct{}), parts: &tsp9bWritable{}}
	w, err := NewWorkflowAgent(WorkflowAgent{Model: r.model, MaxRetries: wf3tmoNoRetries()})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(r.done)
		res, err := w.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: wf3tmoPrompt, Timeout: timeout, Writable: r.parts})
		if err == nil {
			r.mu.Lock()
			r.res = res
			r.mu.Unlock()
			_, err = res.ReadAll()
		}
		r.mu.Lock()
		r.err = err
		r.mu.Unlock()
	}()
	return r
}

// wf3mctAdvance moves the bubble clock on and lets every goroutine settle.
func wf3mctAdvance(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// wf3mctCtx is the context of the first model call.
func (r *wf3mctRun) ctx(t *testing.T) context.Context {
	t.Helper()
	ctxs := r.model.contexts()
	if len(ctxs) == 0 {
		t.Fatal("the model was not called")
	}
	return ctxs[0]
}

// wf3mctWaitDone fails the test when the run does not end (fake hang net).
func (r *wf3mctRun) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(portcarrywfHangNet):
		t.Fatalf("the run did not end within the %v hang net", portcarrywfHangNet)
	}
}

func (r *wf3mctRun) texts() []string {
	r.parts.mu.Lock()
	defer r.parts.mu.Unlock()
	var out []string
	for _, p := range r.parts.parts {
		if p.Type == provider.ChunkTypeText {
			out = append(out, p.Text)
		}
	}
	return out
}

func wf3mctText(after time.Duration, text string) portcarrywfSegment {
	return portcarrywfSegment{after: after, chunks: []provider.StreamChunk{portcarrywfTextDelta("text-1", text)}}
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: createModelCallTimeouts > aborts the returned signal with a step timeout error
func TestTSPortWf3ModelCallTimeoutsStepTimeoutAbortsWithTheStepError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := wf3mctStart(t, context.Background(), nil, &ai.TimeoutConfig{PerStep: wf3tmoDur(250)})
		synctest.Wait()
		wf3mctAdvance(249 * wf3tmoTick)
		if err := r.ctx(t).Err(); err != nil {
			t.Fatalf("model call context after 249 ms = %v, want not aborted", err)
		}
		wf3mctAdvance(wf3tmoTick)
		if r.ctx(t).Err() == nil {
			t.Fatal("model call context after 250 ms is not aborted")
		}
		wf3tmoWantTimeout(t, "cause", context.Cause(r.ctx(t)), "Step timeout of 250ms exceeded")
		r.wait(t)
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: createModelCallTimeouts > fires the first-chunk timeout when no output chunk arrives
func TestTSPortWf3ModelCallTimeoutsFirstChunkFiresWithoutOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := wf3mctStart(t, context.Background(), nil, &ai.TimeoutConfig{FirstChunk: wf3tmoDur(100)})
		synctest.Wait()
		wf3mctAdvance(100 * wf3tmoTick)
		if r.ctx(t).Err() == nil {
			t.Fatal("model call context after 100 ms is not aborted")
		}
		wf3tmoWantTimeout(t, "cause", context.Cause(r.ctx(t)), "First chunk timeout of 100ms exceeded")
		r.wait(t)
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: createModelCallTimeouts > cancels the first-chunk timeout on the first output chunk
func TestTSPortWf3ModelCallTimeoutsFirstChunkCancelledByOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := wf3mctStart(t, context.Background(), []portcarrywfSegment{wf3mctText(50*wf3tmoTick, "a")},
			&ai.TimeoutConfig{FirstChunk: wf3tmoDur(100), PerChunk: wf3tmoDur(500)})
		synctest.Wait()
		wf3mctAdvance(50 * wf3tmoTick)
		if got := r.texts(); len(got) != 1 {
			t.Fatalf("text parts after 50 ms = %v, want the output chunk", got)
		}
		wf3mctAdvance(200 * wf3tmoTick)
		if err := r.ctx(t).Err(); err != nil {
			t.Fatalf("model call context 250 ms in = %v, want not aborted", err)
		}
		// The chunk timeout (500 ms after the chunk) still ends the run.
		wf3mctAdvance(300 * wf3tmoTick)
		wf3tmoWantTimeout(t, "cause", context.Cause(r.ctx(t)), "Chunk timeout of 500ms exceeded")
		r.wait(t)
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: createModelCallTimeouts > starts the chunk timer on the first output chunk and again on each further chunk
//
// The JS timer count (0 before the first chunk, 1 after) is split off as
// #timer-count; Go timers are not countable.
func TestTSPortWf3ModelCallTimeoutsChunkTimerRestartsOnEachOutputChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := wf3mctStart(t, context.Background(), []portcarrywfSegment{wf3mctText(0, "a"), wf3mctText(80*wf3tmoTick, "b")},
			&ai.TimeoutConfig{PerChunk: wf3tmoDur(100)})
		synctest.Wait()
		wf3mctAdvance(80 * wf3tmoTick)
		wf3mctAdvance(80 * wf3tmoTick)
		if got := r.texts(); len(got) != 2 {
			t.Fatalf("text parts = %v, want both output chunks", got)
		}
		if err := r.ctx(t).Err(); err != nil {
			t.Fatalf("model call context 160 ms in = %v, want not aborted", err)
		}
		wf3mctAdvance(20 * wf3tmoTick)
		if r.ctx(t).Err() == nil {
			t.Fatal("model call context 180 ms in is not aborted")
		}
		wf3tmoWantTimeout(t, "cause", context.Cause(r.ctx(t)), "Chunk timeout of 100ms exceeded")
		r.wait(t)
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: createModelCallTimeouts > leaves no timer after clear()
//
// TS counts the JS timers before and after clear() (#timer-count, split off).
// The Go run's own end plays clear(): after a finished run, no timeout fires
// later, whatever the three timeouts were.
func TestTSPortWf3ModelCallTimeoutsNoTimeoutFiresAfterTheRunEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		segs := []portcarrywfSegment{{chunks: []provider.StreamChunk{portcarrywfTextStart("text-1"), portcarrywfTextDelta("text-1", "Hello"), {Type: provider.ChunkTypeTextEnd, ID: "text-1"}, portcarrywfFinishStop()}, close: true}}
		r := wf3mctStart(t, context.Background(), segs, &ai.TimeoutConfig{PerStep: wf3tmoDur(500), FirstChunk: wf3tmoDur(100), PerChunk: wf3tmoDur(100)})
		r.wait(t)
		wf3mctAdvance(1000 * wf3tmoTick)
		var te *ai.TimeoutError
		if cause := context.Cause(r.ctx(t)); errors.As(cause, &te) {
			t.Fatalf("model call context cause after the run = %v, want no timeout", cause)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.err != nil || len(r.res.Steps()) != 1 {
			t.Fatalf("run error = %v, steps = %d, want a finished run with one step", r.err, len(r.res.Steps()))
		}
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: createModelCallTimeouts > starts no timer when the signal is already aborted
//
// The JS timer count is split off as #timer-count. Go: a cancelled context
// starts no model call or a call that is aborted, and no timeout ever fires.
func TestTSPortWf3ModelCallTimeoutsNoTimerForAnAlreadyAbortedContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		d := wf3tmoDur(100)
		r := wf3mctStart(t, ctx, []portcarrywfSegment{wf3mctText(0, "a")}, &ai.TimeoutConfig{PerStep: d, FirstChunk: d, PerChunk: d})
		r.wait(t)
		wf3mctAdvance(1000 * wf3tmoTick)
		var te *ai.TimeoutError
		for i, c := range r.model.contexts() {
			if c.Err() == nil {
				t.Fatalf("model call %d context is not aborted", i)
			}
			if cause := context.Cause(c); errors.As(cause, &te) {
				t.Fatalf("model call %d cause = %v, want the caller's abort, not a timeout", i, cause)
			}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if errors.As(r.err, &te) {
			t.Fatalf("run error = %v, want no timeout error", r.err)
		}
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: createModelCallTimeouts > aborts the returned signal with the reason of the passed signal
//
// The JS timer count (0) is split off as #timer-count: here the caller's
// reason stays the cause after the step timeout's time has passed.
func TestTSPortWf3ModelCallTimeoutsCallerReasonIsTheCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		r := wf3mctStart(t, ctx, nil, &ai.TimeoutConfig{PerStep: wf3tmoDur(100)})
		synctest.Wait()
		reason := errors.New("external abort")
		cancel(reason)
		synctest.Wait()
		c := r.ctx(t)
		if c.Err() == nil || context.Cause(c) != reason {
			t.Fatalf("model call context err = %v, cause = %v, want aborted with the caller's reason", c.Err(), context.Cause(c))
		}
		wf3mctAdvance(500 * wf3tmoTick)
		if context.Cause(c) != reason {
			t.Fatalf("cause after the step timeout's time = %v, want still the caller's reason", context.Cause(c))
		}
		r.wait(t)
	})
}

// wf3mctStream is a provider stream for the readUntilAborted cases: it yields
// its chunks, then waits for Close or for its own error, and counts Close.
type wf3mctStream struct {
	mu     sync.Mutex
	chunks []provider.StreamChunk
	err    error // returned by Next once the chunks are read (blocks when nil)
	done   chan struct{}
	closed int
	once   sync.Once
}

func newWf3mctStream(err error, chunks ...provider.StreamChunk) *wf3mctStream {
	return &wf3mctStream{chunks: chunks, err: err, done: make(chan struct{})}
}

func (s *wf3mctStream) Next() (*provider.StreamChunk, error) {
	s.mu.Lock()
	if len(s.chunks) > 0 {
		c := s.chunks[0]
		s.chunks = s.chunks[1:]
		s.mu.Unlock()
		return &c, nil
	}
	err := s.err
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	<-s.done
	return nil, errors.New("stream closed")
}
func (s *wf3mctStream) Err() error { return nil }
func (s *wf3mctStream) Close() error {
	s.mu.Lock()
	s.closed++
	s.mu.Unlock()
	s.once.Do(func() { close(s.done) })
	return nil
}
func (s *wf3mctStream) closeCount() int { s.mu.Lock(); defer s.mu.Unlock(); return s.closed }

// wf3mctStreamModel returns the stream of the test for every model call.
func wf3mctStreamModel(s provider.TextStream) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", ToolSupport: true,
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return s, nil }}
}

// wf3mctRunStream runs a workflow stream on the model with the writable and
// returns the run's parts, error and the result (the run must end on its own
// or by the context).
func wf3mctRunStream(t *testing.T, ctx context.Context, model provider.LanguageModel) (texts []string, res *WorkflowStreamResult, err error) {
	t.Helper()
	w, werr := NewWorkflowAgent(WorkflowAgent{Model: model, MaxRetries: wf3tmoNoRetries()})
	if werr != nil {
		t.Fatal(werr)
	}
	parts := &tsp9bWritable{}
	res, err = w.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: wf3tmoPrompt, Writable: parts})
	if err == nil {
		wf3tmoWithin(t, "the stream", func() { _, err = res.ReadAll() })
	}
	// The writer goroutine may still be delivering parts: let the bubble settle.
	synctest.Wait()
	parts.mu.Lock()
	defer parts.mu.Unlock()
	for _, p := range parts.parts {
		if p.Type == provider.ChunkTypeText {
			texts = append(texts, p.Text)
		}
	}
	return texts, res, err
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: readUntilAborted > yields all parts of a finite stream in order
func TestTSPortWf3ModelCallTimeoutsReadYieldsAllPartsInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newWf3mctStream(io.EOF,
			portcarrywfTextStart("text-1"), portcarrywfTextDelta("text-1", "1"), portcarrywfTextDelta("text-1", "2"), portcarrywfTextDelta("text-1", "3"),
			provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "text-1"}, portcarrywfFinishStop())
		texts, res, err := wf3mctRunStream(t, context.Background(), wf3mctStreamModel(s))
		if err != nil {
			t.Fatal(err)
		}
		if len(texts) != 3 || texts[0] != "1" || texts[1] != "2" || texts[2] != "3" || res.Text() != "123" {
			t.Fatalf("text parts = %v, text = %q, want 1, 2, 3 in order", texts, res.Text())
		}
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: readUntilAborted > ends when the signal aborts while a read is pending
func TestTSPortWf3ModelCallTimeoutsReadEndsWhenTheContextEndsDuringARead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The provider ignores the context: its stream stays open after "first".
		s := newWf3mctStream(nil, portcarrywfTextStart("text-1"), portcarrywfTextDelta("text-1", "first"))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		time.AfterFunc(20*wf3tmoTick, cancel)
		start := time.Now()
		texts, _, _ := wf3mctRunStream(t, ctx, wf3mctStreamModel(s))
		if len(texts) != 1 || texts[0] != "first" {
			t.Fatalf("text parts = %v, want [first]", texts)
		}
		if elapsed := time.Since(start); elapsed >= wf3tmoElapsedMax {
			t.Fatalf("elapsed %v, want below %v", elapsed, wf3tmoElapsedMax)
		}
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: readUntilAborted > ends at once for an already aborted signal
func TestTSPortWf3ModelCallTimeoutsReadEndsAtOnceForAnAbortedContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newWf3mctStream(nil, portcarrywfTextStart("text-1"), portcarrywfTextDelta("text-1", "first"))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		texts, _, _ := wf3mctRunStream(t, ctx, wf3mctStreamModel(s))
		if len(texts) != 0 {
			t.Fatalf("text parts = %v, want none", texts)
		}
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: readUntilAborted > cancels the source stream when the consumer stops early
//
// The consumer that stops early is the run ending at a timeout, while the
// provider's stream is still open: the source is closed exactly once.
func TestTSPortWf3ModelCallTimeoutsReadClosesTheSourceWhenTheConsumerStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newWf3mctStream(nil, portcarrywfTextStart("text-1"), portcarrywfTextDelta("text-1", "1"))
		w, err := NewWorkflowAgent(WorkflowAgent{Model: wf3mctStreamModel(s), MaxRetries: wf3tmoNoRetries()})
		if err != nil {
			t.Fatal(err)
		}
		res, err := w.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: wf3tmoPrompt, Timeout: &ai.TimeoutConfig{PerChunk: wf3tmoDur(100)}})
		if err != nil {
			t.Fatal(err)
		}
		wf3tmoWithin(t, "the stream", func() { _, _ = res.ReadAll() })
		if n := s.closeCount(); n != 1 {
			t.Fatalf("source stream closed %d times, want 1", n)
		}
	})
}

// TS: packages/workflow/src/model-call-timeouts.test.ts :: readUntilAborted > rethrows an error of the stream
func TestTSPortWf3ModelCallTimeoutsReadRethrowsAStreamError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sentinel := errors.New("provider stream failed")
		s := newWf3mctStream(sentinel)
		_, res, err := wf3mctRunStream(t, context.Background(), wf3mctStreamModel(s))
		if !errors.Is(err, sentinel) && (res == nil || !errors.Is(res.Err(), sentinel)) {
			t.Fatalf("stream error = %v, result error = %v, want the provider's error", err, func() error {
				if res != nil {
					return res.Err()
				}
				return nil
			}())
		}
		var steps []types.StepResult
		if res != nil {
			steps = res.Steps()
		}
		if len(steps) != 0 {
			t.Fatalf("steps = %d, want 0", len(steps))
		}
	})
}
