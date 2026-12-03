package ordered

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Round 116 verify-sweep-lifecycle. Contract: Run(ctx, n, limit, fn) with a
// panicking fn re-raises exactly one panic (the first) on the caller after
// every worker returned and leaves no goroutine; non-panicking calls that were
// started complete; started[] reports exactly the calls that ran.
func TestR116VerifyRunPanicMatrix(t *testing.T) {
	base := runtime.NumGoroutine()
	for n := 1; n <= 5; n++ {
		for limit := 0; limit <= n+1; limit++ {
			for mask := 1; mask < 1<<n; mask++ { // which calls panic
				for _, errMask := range []int{0, 1} { // call 0 also errors when not panicking
					var ran sync.Map
					var got interface{}
					var started []bool
					func() {
						defer func() { got = recover() }()
						started = Run(context.Background(), n, limit, func(i int) error {
							ran.Store(i, true)
							if mask&(1<<i) != 0 {
								time.Sleep(time.Duration(i) * time.Millisecond)
								panic(fmt.Sprintf("p%d", i))
							}
							if errMask == 1 && i == 0 {
								return fmt.Errorf("e")
							}
							return nil
						})
					}()
					want := false
					for i := 0; i < n; i++ {
						if _, ok := ran.Load(i); ok && mask&(1<<i) != 0 {
							want = true
						}
					}
					if want != (got != nil) {
						t.Fatalf("n=%d limit=%d mask=%b err=%d: panic want=%v got=%v", n, limit, mask, errMask, want, got)
					}
					_ = started
				}
			}
		}
	}
	time.Sleep(50 * time.Millisecond)
	if g := runtime.NumGoroutine(); g > base+1 {
		t.Fatalf("goroutines leaked: %d -> %d", base, g)
	}
}

// A call that ends its goroutine with runtime.Goexit (t.FailNow in a tool)
// produced no result: Run must neither hang nor return as if it had, it ends
// the caller's goroutine as a sequential run would, after the siblings ended.
func TestR116VerifyRunGoexitWorker(t *testing.T) {
	for _, limit := range []int{0, 2, 3} {
		ended := make(chan struct{})
		var returned atomic.Bool
		var running atomic.Int32
		go func() {
			defer close(ended)
			Run(context.Background(), 3, limit, func(i int) error {
				running.Add(1)
				defer running.Add(-1)
				if i == 1 {
					runtime.Goexit()
				}
				time.Sleep(10 * time.Millisecond)
				return nil
			})
			returned.Store(true)
		}()
		select {
		case <-ended:
			if returned.Load() {
				t.Fatalf("limit %d: Run returned normally although a call ended with Goexit", limit)
			}
			if running.Load() != 0 {
				t.Fatalf("limit %d: calls still running after the caller ended", limit)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("limit %d: Run hung on Goexit worker", limit)
		}
	}
}
