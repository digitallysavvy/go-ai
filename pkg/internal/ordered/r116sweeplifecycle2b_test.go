package ordered

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// Round 116 sweep-lifecycle2b. A call that panics on a worker goroutine must
// not end the process: the panic is re-raised on the caller's goroutine (as a
// sequential run does) after every worker has returned.
func TestR116Sweep2bRunPanicReachesCaller(t *testing.T) {
	for _, limit := range []int{0, 1, 2, 4} {
		for _, panicAt := range []int{0, 1, 3} {
			var running, finished atomic.Int32
			var got interface{}
			func() {
				defer func() { got = recover() }()
				Run(context.Background(), 4, limit, func(i int) error {
					running.Add(1)
					defer finished.Add(1)
					if i == panicAt {
						panic("boom")
					}
					select {
					case <-time.After(20 * time.Millisecond):
					}
					return nil
				})
			}()
			if got != "boom" {
				t.Fatalf("limit %d panicAt %d: recovered %v, want boom", limit, panicAt, got)
			}
			if running.Load() != finished.Load() {
				t.Fatalf("limit %d panicAt %d: %d calls still running after Run returned", limit, panicAt, running.Load()-finished.Load())
			}
		}
	}
}
