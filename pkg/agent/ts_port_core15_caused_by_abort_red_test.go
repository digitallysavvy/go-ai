//go:build tsportred

package agent

import (
	"context"
	"testing"
	"time"
)

// Failing ports (finding): the TS helper reads at most 5 levels of `cause`
// (depth < 5) and treats a cause cycle as "not caused by abort"; Go's inline
// check is errors.Is, which has no depth limit and does not terminate on a
// cycle. Behind the tsportred tag so the package stays green.

// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return false for an abort error nested beyond the depth limit
func TestTSPortCore15Red_IsCausedByAbortDepthLimit(t *testing.T) {
	if n := tsPC15ErrorHandlerCalls(t, tsPC15WrapAbort(context.Canceled, 5)); n != 1 {
		t.Errorf("ErrorHandler called %d times, want 1 (TS: depth 5 is beyond the limit, not caused by abort)", n)
	}
}

type tsPC15Cycle struct{ msg string }

func (e *tsPC15Cycle) Error() string { return e.msg }
func (e *tsPC15Cycle) Unwrap() error { return e }

// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return false for a cause cycle
func TestTSPortCore15Red_IsCausedByAbortCycle(t *testing.T) {
	done := make(chan int, 1)
	go func() { done <- tsPC15ErrorHandlerCalls(t, &tsPC15Cycle{msg: "failed"}) }()
	select {
	case n := <-done:
		if n != 1 {
			t.Errorf("ErrorHandler called %d times, want 1", n)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Generate did not return for an error whose cause is itself (errors.Is does not terminate)")
	}
}
