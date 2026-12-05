// Package ordered runs indexed work with bounded concurrency, the Go
// equivalent of the TS SDK's mapWithConcurrency used for tool execution.
package ordered

import (
	"context"
	"runtime"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// Run calls fn(i) for each i in [0, n) with at most limit calls running at
// once. limit <= 0 means no limit, and limit == 1 runs the calls one at a time,
// in index order, on the calling goroutine. Workers claim indexes in order.
// Once ctx is done or a call returns an error, no further index is started;
// calls already running finish. Run returns which indexes were started. Callers
// collect results by index, so results stay in index order whatever order the
// calls finish in.
func Run(ctx context.Context, n, limit int, fn func(i int) error) []bool {
	started := make([]bool, n)
	if n == 0 {
		return started
	}
	workers := n
	if limit > 0 && limit < workers {
		workers = limit
	}

	var (
		mu      sync.Mutex
		next    int
		stopped bool
	)
	// TS mapWithConcurrency uses Promise.all(items.map(execute)) when the
	// limit is unset or covers every item: every call starts up front, so a
	// failure or cancellation never prevents a sibling from starting.
	// A context that is already done on entry still starts nothing.
	unbounded := workers == n
	doneOnEntry := ctx != nil && ctx.Err() != nil
	claim := func() (int, bool) {
		mu.Lock()
		defer mu.Unlock()
		if next >= n || (unbounded && doneOnEntry) || (!unbounded && (stopped || (ctx != nil && ctx.Err() != nil))) {
			return 0, false
		}
		i := next
		next++
		started[i] = true
		return i, true
	}
	worker := func() {
		for {
			i, ok := claim()
			if !ok {
				return
			}
			if err := fn(i); err != nil {
				mu.Lock()
				stopped = true
				mu.Unlock()
				return
			}
		}
	}

	if workers == 1 {
		worker()
		return started
	}
	// A panic in a call must reach the caller's goroutine, where the caller
	// can recover it as it can for a sequential run: on a worker goroutine
	// nothing can, and it would end the process. The other running calls
	// finish, no further index starts, and the first panic is re-raised once
	// every worker has returned.
	var (
		wg       sync.WaitGroup
		panicMu  sync.Mutex
		panicked bool
		panicVal interface{}
		goexit   bool
	)
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		// The worker runs the caller's calls. A panic or runtime.Goexit in one
		// reaches done as a fault (with the panic value itself, which is what
		// Run re-raises); wg.Done is done's, after the fault is recorded, so
		// Run never returns before it.
		guard.Go("ordered call", worker, func(f *guard.Fault) {
			if f != nil {
				mu.Lock()
				stopped = true
				mu.Unlock()
				panicMu.Lock()
				switch {
				case f.Kind == guard.Panic:
					// The first panic wins.
					if !panicked {
						panicked, panicVal = true, f.Value
					}
				default:
					// runtime.Goexit in a call (t.FailNow in a tool): the call
					// produced no result. A sequential run ends the caller's
					// goroutine the same way; do that here too instead of
					// returning as if every call had finished.
					goexit = true
				}
				panicMu.Unlock()
			}
			wg.Done()
		})
	}
	wg.Wait()
	if panicked {
		panic(panicVal)
	}
	if goexit {
		runtime.Goexit()
	}
	return started
}
