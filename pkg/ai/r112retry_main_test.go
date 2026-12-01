package ai

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestMain makes the wait before a stream retry instant for the whole
// package: StreamText waits 2 s, 4 s, ... before each stream retry (TS
// a13a1daa1c), which no test should sit through. The delay itself is
// asserted by the r112retry tests through InternalOptions.retryWait, and the
// real wait by TestR112retryWaitStreamRetry*.
func TestMain(m *testing.M) {
	streamRetryWait = func(ctx context.Context, _ time.Duration, interrupt, closed <-chan struct{}) retryWaitEnd {
		return waitStreamRetry(ctx, 0, interrupt, closed)
	}
	os.Exit(m.Run())
}
