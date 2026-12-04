package workflow

import (
	"context"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Contract: ChanHarnessWorkflowWriter never panics or blocks for ever, every
// Write that returned nil was delivered exactly once, and after Close
// returned every Write fails; a ctx end releases blocked writers. Cells:
// buffer 0..2 x consumer (reads all / reads some then stops / never reads) x
// close timing x ctx cancel timing x writers 1..4, seeded random.
func TestR117coreChanWriterCells(t *testing.T) {
	for seed := int64(0); seed < 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		buf := rng.Intn(3)
		consumer := rng.Intn(3) // 0 all, 1 some, 2 never
		writers := 1 + rng.Intn(4)
		closeAfter := rng.Intn(4)  // 0 never, else after k microsleeps
		cancelAfter := rng.Intn(4) // idem
		useCtx := rng.Intn(2) == 0

		ch := make(chan ai.UIMessageChunk, buf)
		ctx, cancel := context.WithCancel(context.Background())
		var w *ChanHarnessWorkflowWriter
		if useCtx {
			w = NewChanHarnessWorkflowWriterContext(ctx, ch)
		} else {
			w = NewChanHarnessWorkflowWriter(ch)
		}
		var received, ok atomic.Int64
		consumerDone := make(chan struct{})
		stopConsumer := make(chan struct{})
		go func() {
			defer close(consumerDone)
			n := 0
			for {
				if consumer == 2 {
					<-stopConsumer
					return
				}
				if consumer == 1 && n >= 2 {
					<-stopConsumer
					return
				}
				select {
				case _, open := <-ch:
					if !open {
						return
					}
					n++
					received.Add(1)
				case <-stopConsumer:
					return
				}
			}
		}()
		var wg sync.WaitGroup
		for i := 0; i < writers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 5; j++ {
					if err := w.Write(ai.UIMessageChunk{"type": "x"}); err == nil {
						ok.Add(1)
					}
				}
			}()
		}
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			if closeAfter > 0 {
				time.Sleep(time.Duration(closeAfter) * 200 * time.Microsecond)
				_ = w.Close()
				_ = w.Close() // idempotent
			}
		}()
		if cancelAfter > 0 {
			go func() { time.Sleep(time.Duration(cancelAfter) * 200 * time.Microsecond); cancel() }()
		}
		doneW := make(chan struct{})
		go func() { wg.Wait(); close(doneW) }()
		// writers blocked with no close, no ctx end and no consumer are
		// legitimately waiting: release them as the owner would.
		select {
		case <-doneW:
		case <-time.After(3 * time.Second):
			if closeAfter == 0 && (!useCtx || cancelAfter == 0) && consumer != 0 {
				_ = w.Close()
				<-doneW
			} else {
				t.Fatalf("seed %d: writers blocked (buf=%d consumer=%d close=%d cancel=%d ctx=%v)", seed, buf, consumer, closeAfter, cancelAfter, useCtx)
			}
		}
		<-closed
		_ = w.Close()
		if err := w.Write(ai.UIMessageChunk{"type": "late"}); err == nil {
			t.Fatalf("seed %d: Write after Close succeeded", seed)
		}
		// drain what is buffered, then compare counts
		close(stopConsumer)
		<-consumerDone
		for {
			select {
			case _, open := <-ch:
				if !open {
					goto counted
				}
				received.Add(1)
				continue
			default:
			}
			break
		}
	counted:
		if received.Load() != ok.Load() {
			// a consumer that stopped early leaves successes in the buffer
			// already drained above; the counts must agree
			t.Fatalf("seed %d: %d writes returned nil but %d chunks arrived (buf=%d consumer=%d)", seed, ok.Load(), received.Load(), buf, consumer)
		}
		cancel()
	}
}
