package ai

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS a13a1daa1c stream-text-retry-delay.test.ts: stream retries wait with
// exponential backoff (2 s, 4 s, 8 s ...) and honour retry headers. The Go
// tests record the delays through InternalOptions.retryWait (no real sleeps).

// r112retryHeaderStream is a provider stream that exposes response headers.
type r112retryHeaderStream struct {
	provider.TextStream
	headers map[string]string
}

func (s *r112retryHeaderStream) ResponseHeaders() map[string]string { return s.headers }

// r112retryWaits records the delay of every retry wait and ends it as elapsed.
type r112retryWaits struct {
	mu     sync.Mutex
	delays []time.Duration
	log    *[]string
}

func (w *r112retryWaits) wait(_ context.Context, d time.Duration, _, _ <-chan struct{}) retryWaitEnd {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.delays = append(w.delays, d)
	if w.log != nil {
		*w.log = append(*w.log, "wait")
	}
	return retryWaitElapsed
}

func (w *r112retryWaits) got() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]time.Duration(nil), w.delays...)
}

// r112retryModel fails the first `failures` calls with errChunk (on a stream
// that exposes headers) and then streams "hello".
func r112retryModel(calls *port2streamCalls, failures int, headers map[string]string, errChunk provider.StreamChunk) *testutil.MockLanguageModel {
	return port2streamModel(calls, func(n int, _ context.Context) (provider.TextStream, error) {
		if n <= failures {
			return &r112retryHeaderStream{TextStream: testutil.NewMockTextStream([]provider.StreamChunk{errChunk}), headers: headers}, nil
		}
		return &r112retryHeaderStream{TextStream: testutil.NewMockTextStream(port2streamTextChunks("hello")), headers: headers}, nil
	})
}

var r112retryOverload = provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New("temporarily overloaded"), Text: "temporarily overloaded"}

var r112retryClock = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func r112retryRun(t *testing.T, opts StreamTextOptions, waits *r112retryWaits) *StreamTextResult {
	t.Helper()
	opts.Prompt = "test"
	if opts.OnError == nil {
		opts.OnError = func(context.Context, error) {}
	}
	opts.Internal = &InternalOptions{retryWait: waits.wait, now: func() time.Time { return r112retryClock }}
	return r71streamRun(t, opts)
}

// TS: streamText retry delay > should back off for 2s then 4s before
// recovering from an overload
func TestR112retryBackoffDoublesBetweenRetries(t *testing.T) {
	calls := &port2streamCalls{}
	waits := &r112retryWaits{}
	r := r112retryRun(t, StreamTextOptions{Model: r112retryModel(calls, 2, nil, r112retryOverload), StreamRetries: intPtr(3)}, waits)
	if r.Text() != "hello" || calls.len() != 3 {
		t.Fatalf("text %q, calls %d", r.Text(), calls.len())
	}
	if want := []time.Duration{2 * time.Second, 4 * time.Second}; !reflect.DeepEqual(waits.got(), want) {
		t.Fatalf("delays = %v, want %v", waits.got(), want)
	}
}

// Automatic and callback retries share the exponent: a callback retry after
// two automatic ones waits 8 s.
func TestR112retryCallbackRetryContinuesTheExponent(t *testing.T) {
	calls := &port2streamCalls{}
	waits := &r112retryWaits{}
	r := r112retryRun(t, StreamTextOptions{
		Model: r112retryModel(calls, 3, nil, r112retryOverload), StreamRetries: intPtr(2),
		OnErrorRetry: func(context.Context, StreamTextOnErrorRetryEvent) bool { return true },
	}, waits)
	if r.Text() != "hello" || calls.len() != 4 {
		t.Fatalf("text %q, calls %d", r.Text(), calls.len())
	}
	if want := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}; !reflect.DeepEqual(waits.got(), want) {
		t.Fatalf("delays = %v, want %v", waits.got(), want)
	}
}

// TS: should respect response headers $headers
func TestR112retryRespectsResponseHeaders(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    time.Duration
	}{
		{"retry-after 1", map[string]string{"retry-after": "1"}, time.Second},
		{"retry-after-ms 125", map[string]string{"retry-after-ms": "125"}, 125 * time.Millisecond},
		{"Retry-After 1", map[string]string{"Retry-After": "1"}, time.Second},
		{"retry-after http date under a fixed clock", map[string]string{"retry-after": "Thu, 01 Jan 2026 00:00:01 GMT"}, time.Second},
		{"Retry-After-Ms wins over retry-after", map[string]string{"Retry-After-Ms": "125", "retry-after": "1"}, 125 * time.Millisecond},
		{"retry-after invalid", map[string]string{"retry-after": "invalid"}, 2 * time.Second},
		{"retry-after-ms negative", map[string]string{"retry-after-ms": "-1"}, 2 * time.Second},
		{"retry-after 60", map[string]string{"retry-after": "60"}, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := &port2streamCalls{}
			waits := &r112retryWaits{}
			r := r112retryRun(t, StreamTextOptions{Model: r112retryModel(calls, 1, tc.headers, r112retryOverload), StreamRetries: intPtr(1)}, waits)
			if r.Text() != "hello" || !reflect.DeepEqual(waits.got(), []time.Duration{tc.want}) {
				t.Fatalf("text %q, delays %v, want %v", r.Text(), waits.got(), tc.want)
			}
		})
	}
}

// TS: should prefer error response headers over stream response headers
func TestR112retryPrefersErrorHeadersOverStreamHeaders(t *testing.T) {
	calls := &port2streamCalls{}
	waits := &r112retryWaits{}
	apiErr := &providererrors.ProviderError{Message: "overloaded", StatusCode: 503, ResponseHeaders: map[string]string{"Retry-After-Ms": "100"}}
	chunk := provider.StreamChunk{Type: provider.ChunkTypeError, Err: apiErr, Text: "overloaded"}
	r := r112retryRun(t, StreamTextOptions{Model: r112retryModel(calls, 1, map[string]string{"retry-after": "1"}, chunk), StreamRetries: intPtr(1)}, waits)
	if r.Text() != "hello" || !reflect.DeepEqual(waits.got(), []time.Duration{100 * time.Millisecond}) {
		t.Fatalf("text %q, delays %v", r.Text(), waits.got())
	}
}

// TS: should wait until onError completes before delaying callback-directed
// retries
func TestR112retryWaitsForOnErrorBeforeDelaying(t *testing.T) {
	var log []string
	var logMu sync.Mutex
	add := func(s string) { logMu.Lock(); log = append(log, s); logMu.Unlock() }
	calls := &port2streamCalls{}
	waits := &r112retryWaits{}
	waits.log = &log
	// The wait appends under waits.mu; guard reads of log by the single
	// goroutine that runs the pump (OnErrorRetry and wait run on it).
	r := r112retryRun(t, StreamTextOptions{
		Model: r112retryModel(calls, 1, nil, r112retryOverload), StreamRetries: intPtr(0),
		OnErrorRetry: func(context.Context, StreamTextOnErrorRetryEvent) bool {
			add("onError start")
			add("onError done")
			return true
		},
	}, waits)
	if r.Text() != "hello" {
		t.Fatalf("text %q", r.Text())
	}
	logMu.Lock()
	defer logMu.Unlock()
	if want := []string{"onError start", "onError done", "wait"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("order = %v, want %v", log, want)
	}
	if !reflect.DeepEqual(waits.got(), []time.Duration{2 * time.Second}) {
		t.Fatalf("delays = %v", waits.got())
	}
}

// Many retries: the delay doubles, saturates and is never negative.
func TestR112retryManyRetriesNeverNegativeOrOverflow(t *testing.T) {
	const retries = 80
	calls := &port2streamCalls{}
	waits := &r112retryWaits{}
	r := r112retryRun(t, StreamTextOptions{Model: r112retryModel(calls, retries, nil, r112retryOverload), StreamRetries: intPtr(retries)}, waits)
	if r.Text() != "hello" {
		t.Fatalf("text %q", r.Text())
	}
	got := waits.got()
	if len(got) != retries {
		t.Fatalf("%d waits", len(got))
	}
	for i, d := range got {
		if d <= 0 || (i > 0 && d < got[i-1]) {
			t.Fatalf("delay %d = %v after %v", i, d, got[i-1])
		}
	}
	if got[0] != 2*time.Second || got[1] != 4*time.Second || got[retries-1] != time.Duration(1<<63-1) {
		t.Fatalf("delays %v ... %v", got[:2], got[retries-1])
	}
}

// r112retryBlockingWait is the real wait, with a long delay, that tells the
// test it is waiting.
func r112retryBlockingWait(waiting chan<- struct{}) streamRetryWaitFunc {
	var once sync.Once
	return func(ctx context.Context, _ time.Duration, interrupt, closed <-chan struct{}) retryWaitEnd {
		once.Do(func() { close(waiting) })
		return waitStreamRetry(ctx, time.Hour, interrupt, closed)
	}
}

// TS: should abort the retry wait without calling the provider again
func TestR112retryAbortEndsTheWaitWithoutCallingTheProvider(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiting := make(chan struct{})
	calls := &port2streamCalls{}
	aborts := 0
	var mu sync.Mutex
	r, err := StreamText(ctx, StreamTextOptions{
		Model: r112retryModel(calls, 1, nil, r112retryOverload), Prompt: "test", StreamRetries: intPtr(1),
		OnError:      func(context.Context, error) {},
		OnAbortEvent: func(context.Context, GenerateTextAbortEvent) { mu.Lock(); aborts++; mu.Unlock() },
		Internal:     &InternalOptions{retryWait: r112retryBlockingWait(waiting)},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-waiting
	cancel()
	_ = r.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	if calls.len() != 1 || aborts != 1 {
		t.Fatalf("calls %d, aborts %d", calls.len(), aborts)
	}
}

// TS: should cancel the retry wait when the consumer cancels the stream
func TestR112retryConsumerCloseEndsTheWait(t *testing.T) {
	waiting := make(chan struct{})
	calls := &port2streamCalls{}
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r112retryModel(calls, 1, nil, r112retryOverload), Prompt: "test", StreamRetries: intPtr(1),
		OnError:  func(context.Context, error) {},
		Internal: &InternalOptions{retryWait: r112retryBlockingWait(waiting)},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-waiting
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	<-r.processingDone
	if calls.len() != 1 {
		t.Fatalf("calls = %d", calls.len())
	}
}

// TS (steering interrupt): should redo the step without waiting for the
// backoff when the interrupt arrives during a stream retry wait
func TestR112retryInterruptDuringTheWaitRedoesTheStepAtOnce(t *testing.T) {
	steering := NewSteering()
	waiting := make(chan struct{})
	calls := &port2streamCalls{}
	model := port2streamModel(calls, func(n int, _ context.Context) (provider.TextStream, error) {
		if n == 1 {
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, r112retryOverload}), nil
		}
		return testutil.NewMockTextStream(port2streamTextChunks("It is sunny in Paris, Texas.")), nil
	})
	result, err := StreamText(context.Background(), StreamTextOptions{
		Model: model, Prompt: "What is the weather in Paris?", ExperimentalSteering: steering,
		StreamRetries: intPtr(1), OnError: func(context.Context, error) {},
		Internal: &InternalOptions{retryWait: r112retryBlockingWait(waiting)},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-waiting
	if calls.len() != 1 {
		t.Fatalf("calls before the interrupt = %d", calls.len())
	}
	handle := steering.Steer(port2streamSteerText, WithSteerInterrupt())
	chunks := port2streamCollect(t, result)
	if calls.len() != 2 || port2streamLastUserText(calls.opts[1]) != port2streamSteerText {
		t.Fatalf("calls = %d", calls.len())
	}
	if port2streamCount(chunks, provider.ChunkTypeError) != 0 || result.Text() != "It is sunny in Paris, Texas." {
		t.Fatalf("parts = %v, text = %q", port2streamTypes(chunks), result.Text())
	}
	if o := waitOutcome(t, handle); !o.Delivered || o.StepNumber != 0 {
		t.Fatalf("outcome = %+v", o)
	}
}

// A step timeout that passes during the wait ends the step with the timeout
// error; the model is not called again.
func TestR112retryStepTimeoutEndsTheWait(t *testing.T) {
	waiting := make(chan struct{})
	calls := &port2streamCalls{}
	result, err := StreamText(context.Background(), StreamTextOptions{
		Model: r112retryModel(calls, 1, nil, r112retryOverload), Prompt: "test", StreamRetries: intPtr(1),
		Timeout:  &TimeoutConfig{PerStep: r82streamDur(30)},
		OnError:  func(context.Context, error) {},
		Internal: &InternalOptions{retryWait: r112retryBlockingWait(waiting)},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = result.ConsumeStream()
	if calls.len() != 1 || result.Err() == nil {
		t.Fatalf("calls %d, err %v", calls.len(), result.Err())
	}
}

// The real wait ends on each signal, never blocks past it, starts no
// goroutine and ends a pre-cancelled wait even with a zero delay.
func TestR112retryWaitStreamRetryEnds(t *testing.T) {
	closedCh := func() <-chan struct{} { c := make(chan struct{}); close(c); return c }
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		d         time.Duration
		interrupt <-chan struct{}
		closed    <-chan struct{}
		want      retryWaitEnd
	}{
		{"elapsed", context.Background(), 0, nil, nil, retryWaitElapsed},
		{"aborted", cancelled, time.Hour, nil, nil, retryWaitAborted},
		{"aborted with zero delay", cancelled, 0, nil, nil, retryWaitAborted},
		{"interrupted", context.Background(), time.Hour, closedCh(), nil, retryWaitInterrupted},
		{"closed", context.Background(), time.Hour, nil, closedCh(), retryWaitClosed},
		{"negative delay", context.Background(), -time.Hour, nil, nil, retryWaitElapsed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := runtime.NumGoroutine()
			for i := 0; i < 50; i++ {
				if got := waitStreamRetry(tc.ctx, tc.d, tc.interrupt, tc.closed); got != tc.want {
					t.Fatalf("end = %v, want %v", got, tc.want)
				}
			}
			if after := runtime.NumGoroutine(); after > before {
				t.Fatalf("goroutines %d -> %d", before, after)
			}
		})
	}
	// A wait that is cancelled while it blocks returns with the context
	// error's end and leaves no goroutine.
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan retryWaitEnd)
	go func() { done <- waitStreamRetry(ctx, time.Hour, nil, nil) }()
	stop()
	if got := <-done; got != retryWaitAborted {
		t.Fatalf("end = %v", got)
	}
}
