package ai

import (
	"errors"
	"runtime"
	"sort"
	"sync"
	"testing"
)

// Ports of provider-utils delayed-promise.test.ts against streamPromise, the
// Go DelayedPromise (resolved or rejected once; wait blocks until then). Go
// idioms: `await dp.promise` is wait(); a rejection is wait's error; a
// `.then` / `.catch` callback is a goroutine that calls wait. TS advances fake
// timers by 10 ms to show the promise still blocks; Go yields to the waiting
// goroutines instead (no sleep) and checks that none has returned.

// tsDPWaiter runs wait on its own goroutine and reports its result once.
type tsDPWaiter struct {
	out chan tsDPResult
}

type tsDPResult struct {
	v   string
	err error
}

func tsDPWait(p *streamPromise[string]) tsDPWaiter {
	w := tsDPWaiter{out: make(chan tsDPResult, 1)}
	go func() {
		v, err := p.wait()
		w.out <- tsDPResult{v, err}
	}()
	return w
}

// tsDPStillBlocked yields to the other goroutines and fails if a waiter has
// returned (the promise is not settled yet).
func tsDPStillBlocked(t *testing.T, p *streamPromise[string], ws ...tsDPWaiter) {
	t.Helper()
	for i := 0; i < 100; i++ {
		runtime.Gosched()
	}
	if !p.isPending() {
		t.Fatal("the promise settled before resolve or reject")
	}
	for i, w := range ws {
		select {
		case r := <-w.out:
			t.Fatalf("waiter %d returned before the promise settled: %+v", i, r)
		default:
		}
	}
}

func tsDPWantValue(t *testing.T, p *streamPromise[string], want string) {
	t.Helper()
	v, err := p.wait()
	if err != nil || v != want {
		t.Fatalf("wait = %q, %v; want %q", v, err, want)
	}
}

func tsDPWantError(t *testing.T, p *streamPromise[string], want string) {
	t.Helper()
	_, err := p.wait()
	if err == nil || err.Error() != want {
		t.Fatalf("wait error = %v, want %q", err, want)
	}
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should resolve when accessed after resolution
func TestTSPortDelayedPromiseResolveThenAccess(t *testing.T) {
	dp := newStreamPromise[string]()
	dp.resolve("success")
	tsDPWantValue(t, dp, "success")
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should reject when accessed after rejection
func TestTSPortDelayedPromiseRejectThenAccess(t *testing.T) {
	dp := newStreamPromise[string]()
	dp.reject(errors.New("failure"))
	tsDPWantError(t, dp, "failure")
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should resolve when accessed before resolution
func TestTSPortDelayedPromiseAccessThenResolve(t *testing.T) {
	dp := newStreamPromise[string]()
	w := tsDPWait(dp)
	dp.resolve("success")
	if r := <-w.out; r.err != nil || r.v != "success" {
		t.Fatalf("wait = %+v, want success", r)
	}
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should reject when accessed before rejection
func TestTSPortDelayedPromiseAccessThenReject(t *testing.T) {
	dp := newStreamPromise[string]()
	w := tsDPWait(dp)
	dp.reject(errors.New("failure"))
	if r := <-w.out; r.err == nil || r.err.Error() != "failure" {
		t.Fatalf("wait = %+v, want the error failure", r)
	}
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should maintain the resolved state after multiple accesses
func TestTSPortDelayedPromiseResolvedStateKept(t *testing.T) {
	dp := newStreamPromise[string]()
	dp.resolve("success")
	tsDPWantValue(t, dp, "success")
	tsDPWantValue(t, dp, "success")
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should maintain the rejected state after multiple accesses
func TestTSPortDelayedPromiseRejectedStateKept(t *testing.T) {
	dp := newStreamPromise[string]()
	dp.reject(errors.New("failure"))
	tsDPWantError(t, dp, "failure")
	tsDPWantError(t, dp, "failure")
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should block until resolved when accessed before resolution
func TestTSPortDelayedPromiseBlocksUntilResolved(t *testing.T) {
	dp := newStreamPromise[string]()
	w := tsDPWait(dp)
	tsDPStillBlocked(t, dp, w)
	dp.resolve("delayed-success")
	if r := <-w.out; r.err != nil || r.v != "delayed-success" {
		t.Fatalf("wait = %+v, want delayed-success", r)
	}
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should block until rejected when accessed before rejection
func TestTSPortDelayedPromiseBlocksUntilRejected(t *testing.T) {
	dp := newStreamPromise[string]()
	w := tsDPWait(dp)
	tsDPStillBlocked(t, dp, w)
	dp.reject(errors.New("delayed-failure"))
	if r := <-w.out; r.err == nil || r.err.Error() != "delayed-failure" {
		t.Fatalf("wait = %+v, want the error delayed-failure", r)
	}
}

// TS: packages/provider-utils/src/delayed-promise.test.ts :: DelayedPromise > should resolve all pending promises when resolved after access
func TestTSPortDelayedPromiseResolvesAllWaiters(t *testing.T) {
	dp := newStreamPromise[string]()
	var mu sync.Mutex
	var results []string
	var wg sync.WaitGroup
	for _, name := range []string{"first", "second"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := dp.wait()
			if err != nil {
				t.Errorf("%s: wait error %v", name, err)
				return
			}
			mu.Lock()
			results = append(results, name+": "+v)
			mu.Unlock()
		}()
	}
	tsDPStillBlocked(t, dp)
	mu.Lock()
	if len(results) != 0 {
		t.Fatalf("results before resolve = %v", results)
	}
	mu.Unlock()
	dp.resolve("success")
	wg.Wait()
	sort.Strings(results)
	if len(results) != 2 || results[0] != "first: success" || results[1] != "second: success" {
		t.Fatalf("results = %v", results)
	}
}
