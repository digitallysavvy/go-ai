package workflow

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Verifier (round 116, verify-sweep-lifecycle3): ChanHarnessWorkflowWriter
// with W concurrent writers x a reader that leaves after k chunks (or never) x
// Close at a random moment (once or twice, from any goroutine) x writer ctx
// cancel. Contract: no panic, every Write returns, and a Write that returned
// nil put its chunk on the channel (no silent drop): after Close the reader
// sees exactly the chunks of the nil-returning Writes.
func TestR116VerifyLifecycle3ChanWriterGenerated(t *testing.T) {
	for seed := int64(1); seed <= 60; seed++ {
		seed := seed
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			writers := 1 + rng.Intn(4)
			perWriter := 1 + rng.Intn(6)
			capacity := rng.Intn(4)
			readerTakes := rng.Intn(writers*perWriter + 2) // reader leaves after this many
			useCtx := rng.Intn(2) == 0
			cancelAfter := time.Duration(rng.Intn(4)) * time.Millisecond
			closeAfter := time.Duration(rng.Intn(4)) * time.Millisecond
			closeTwice := rng.Intn(2) == 0
			closeFromReader := rng.Intn(3) == 0

			ch := make(chan ai.UIMessageChunk, capacity)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var w *ChanHarnessWorkflowWriter
			if useCtx {
				w = NewChanHarnessWorkflowWriterContext(ctx, ch)
			} else {
				w = NewChanHarnessWorkflowWriter(ch)
			}

			var okMu sync.Mutex
			okSet := map[string]bool{}
			var wg sync.WaitGroup
			for i := 0; i < writers; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("Write panicked: %v", r)
						}
					}()
					for j := 0; j < perWriter; j++ {
						id := fmt.Sprintf("%d-%d", i, j)
						if err := w.Write(ai.UIMessageChunk{"type": "x", "id": id}); err == nil {
							okMu.Lock()
							okSet[id] = true
							okMu.Unlock()
						}
					}
				}(i)
			}

			got := map[string]int{}
			var gotMu sync.Mutex
			readerDone := make(chan struct{})
			closeOnce := func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("Close panicked: %v", r)
					}
				}()
				_ = w.Close()
				if closeTwice {
					_ = w.Close()
				}
			}
			go func() {
				defer close(readerDone)
				n := 0
				for n < readerTakes {
					c, ok := <-ch
					if !ok {
						return
					}
					gotMu.Lock()
					got[c["id"].(string)]++
					gotMu.Unlock()
					n++
				}
				if closeFromReader {
					closeOnce()
				}
				// the reader has left: it only drains after Close
			}()
			if useCtx {
				time.AfterFunc(cancelAfter, cancel)
			}
			time.AfterFunc(closeAfter, closeOnce)
			if !useCtx || cancelAfter > 0 {
				// make sure the run ends even when the reader left and nothing
				// else ends it: Close is always called eventually
				time.AfterFunc(closeAfter+20*time.Millisecond, closeOnce)
			}

			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatalf("a Write never returned (writers=%d per=%d cap=%d take=%d ctx=%v)", writers, perWriter, capacity, readerTakes, useCtx)
			}
			<-readerDone
			// drain the rest (the channel is closed by Close)
			closeOnce()
			for c := range ch {
				gotMu.Lock()
				got[c["id"].(string)]++
				gotMu.Unlock()
			}
			okMu.Lock()
			defer okMu.Unlock()
			for id := range okSet {
				if got[id] != 1 {
					t.Fatalf("Write %s returned nil but the chunk reached the channel %d times (silent drop)", id, got[id])
				}
			}
			for id, c := range got {
				if !okSet[id] {
					t.Fatalf("chunk %s reached the channel (x%d) although its Write returned an error", id, c)
				}
			}
		})
	}
}
