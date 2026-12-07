package ai

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"
)

// TestMain makes the stream-retry wait instant for the package. This test
// pins that production StreamText uses the real wait (waitStreamRetry), and
// drives that real wait through StreamText with a real, tiny delay: the timer
// elapses and the model is called again; a cancel while the real timer runs
// ends the stream without a second call.
func TestR112integStreamRetryUsesTheRealWait(t *testing.T) {
	if reflect.ValueOf(r112retryProductionWait).Pointer() != reflect.ValueOf(waitStreamRetry).Pointer() {
		t.Fatal("the production stream-retry wait is not waitStreamRetry")
	}

	// Elapsed: the computed delay (2 s) is replaced by 1 ms, the real timer
	// runs out, and the retry happens.
	calls := &port2streamCalls{}
	var mu sync.Mutex
	var asked []time.Duration
	wait := func(ctx context.Context, d time.Duration, interrupt, closed <-chan struct{}) retryWaitEnd {
		mu.Lock()
		asked = append(asked, d)
		mu.Unlock()
		return waitStreamRetry(ctx, time.Millisecond, interrupt, closed)
	}
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r112retryModel(calls, 1, nil, r112retryOverload), Prompt: "test", StreamRetries: intPtr(1),
		Internal: &InternalOptions{retryWait: wait},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.ConsumeStream()
	mu.Lock()
	got := append([]time.Duration(nil), asked...)
	mu.Unlock()
	if r.Text() != "hello" || calls.len() != 2 || !reflect.DeepEqual(got, []time.Duration{2 * time.Second}) {
		t.Fatalf("text %q, calls %d, delays %v", r.Text(), calls.len(), got)
	}

	// Cancelled: the real wait with a real delay is running when the caller
	// cancels; the wait ends at once and the provider is not called again.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls2 := &port2streamCalls{}
	waiting := make(chan struct{})
	var once sync.Once
	wait2 := func(ctx context.Context, _ time.Duration, interrupt, closed <-chan struct{}) retryWaitEnd {
		once.Do(func() { close(waiting) })
		return waitStreamRetry(ctx, time.Minute, interrupt, closed)
	}
	r2, err := StreamText(ctx, StreamTextOptions{
		Model: r112retryModel(calls2, 1, nil, r112retryOverload), Prompt: "test", StreamRetries: intPtr(1),
		OnError:  func(context.Context, error) {},
		Internal: &InternalOptions{retryWait: wait2},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-waiting
	cancel()
	_ = r2.ConsumeStream()
	if n := calls2.len(); n != 1 {
		t.Fatalf("calls after cancel = %d", n)
	}
}
