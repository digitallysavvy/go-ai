package ai

import (
	"context"
	"time"
)

// retryWaitEnd says how the wait before a stream retry ended.
type retryWaitEnd int

const (
	// retryWaitElapsed: the delay passed; the model is called again.
	retryWaitElapsed retryWaitEnd = iota
	// retryWaitAborted: the caller aborted or a timeout passed.
	retryWaitAborted
	// retryWaitInterrupted: a steering interrupt arrived; the step is made
	// again at once.
	retryWaitInterrupted
	// retryWaitClosed: the consumer closed the stream.
	retryWaitClosed
)

// streamRetryWaitFunc waits d before a stream retry (TS delay() with the
// retry abort signal). interrupt and closed may be nil channels.
type streamRetryWaitFunc func(ctx context.Context, d time.Duration, interrupt, closed <-chan struct{}) retryWaitEnd

// streamRetryWait is the wait StreamText uses; tests replace it in TestMain
// (see InternalOptions.retryWait for a per-run replacement).
var streamRetryWait streamRetryWaitFunc = waitStreamRetry

// waitStreamRetry waits d on one timer. It starts no goroutine and stops its
// timer on every return, so a cancelled wait leaves nothing behind. An abort
// that already happened wins over a zero delay (TS throwIfAborted).
func waitStreamRetry(ctx context.Context, d time.Duration, interrupt, closed <-chan struct{}) retryWaitEnd {
	if ctx.Err() != nil {
		return retryWaitAborted
	}
	select {
	case <-closed:
		return retryWaitClosed
	default:
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return retryWaitElapsed
	case <-ctx.Done():
		return retryWaitAborted
	case <-interrupt:
		return retryWaitInterrupted
	case <-closed:
		return retryWaitClosed
	}
}
