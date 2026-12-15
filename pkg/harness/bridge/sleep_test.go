package bridge

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Ports TS utils/sleep.test.ts.
// doneWatchCtx tells the test when Sleep has asked for Done(), i.e. is about to
// block in its select, so the cancel that follows really ends a running wait
// (cancelling before the goroutine ran would pass through the early return).
type doneWatchCtx struct {
	context.Context
	asked chan struct{}
	once  sync.Once
}

func (c *doneWatchCtx) Done() <-chan struct{} {
	c.once.Do(func() { close(c.asked) })
	return c.Context.Done()
}

// TS: packages/harness/src/utils/sleep.test.ts :: sleep > resolves when the abort signal fires
func TestSleep_ReturnsWhenContextIsCancelled(t *testing.T) {
	base, cancel := context.WithCancel(context.Background())
	ctx := &doneWatchCtx{Context: base, asked: make(chan struct{})}
	done := make(chan struct{})
	go func() { Sleep(ctx, time.Hour); close(done) }()
	select {
	case <-ctx.asked:
	case <-time.After(30 * time.Second):
		t.Fatal("Sleep never started waiting")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second): // hang net
		t.Fatal("Sleep did not return after cancellation")
	}
}

// TS: packages/harness/src/utils/sleep.test.ts :: sleep > resolves immediately for an already-aborted signal
func TestSleep_ReturnsImmediatelyForCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { Sleep(ctx, time.Hour); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second): // hang net
		t.Fatal("Sleep waited on a cancelled context")
	}
}
