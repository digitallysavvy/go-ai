package bridge

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// A Seal or Retire on another goroutine can stop the idle Emit worker between
// callEmit taking it and handing the part over: the guard.Worker then answers
// "stopped" without running the part. The part is delivered once on a fresh
// worker (the hand-written worker panicked sending on a closed channel; a bare
// substitution would have lost the part).
func TestR120mharnessDeliveryRetriesAPartOfAStoppedWorker(t *testing.T) {
	snap := gosnap.Take()
	ch := NewChannel(ChannelOptions{})
	d := NewDelivery(ch)
	var mu sync.Mutex
	var got []string
	emit := func(p harness.StreamPart) {
		mu.Lock()
		got = append(got, p.(*harness.TextDeltaPart).Delta)
		mu.Unlock()
	}
	d.callEmit(emit, &harness.TextDeltaPart{ID: "t", Delta: "a"})
	d.mu.Lock()
	old := d.w
	d.mu.Unlock()
	old.Close() // stopped under the delivery: d.w still points at it
	d.callEmit(emit, &harness.TextDeltaPart{ID: "t", Delta: "b"})
	d.mu.Lock()
	renewed := d.w != old
	d.stopWorkerLocked()
	d.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("delivered %v, want [a b] once each", got)
	}
	if !renewed {
		t.Fatal("the stopped worker was not replaced")
	}
	snap.Settled(t)
}

// The channel's ordered queue goroutine is rooted in the guard: a fault of the
// SDK's own bookkeeping in it is reported, and the work queued behind it still
// runs (queueDone starts the queue again), exactly once.
func TestR120mharnessQueueDoneRestartsTheQueue(t *testing.T) {
	snap := gosnap.Take()
	var reports atomic.Int64
	ch := NewChannel(ChannelOptions{OnBridgeError: func(*harness.ErrorPart) { reports.Add(1) }})
	ran := make(chan int, 4)
	ch.qmu.Lock()
	ch.qRunning = true // a run just ended in a fault with these items still queued
	ch.queue = append(ch.queue, func() { ran <- 1 }, func() { ran <- 2 })
	ch.qmu.Unlock()
	ch.queueDone(&guard.Fault{What: "the channel queue", Kind: guard.Goexit})
	if a, b := <-ran, <-ran; a != 1 || b != 2 {
		t.Fatalf("queued work ran as %d, %d, want 1, 2", a, b)
	}
	for { // the restarted run ends and clears qRunning
		ch.qmu.Lock()
		running := ch.qRunning
		ch.qmu.Unlock()
		if !running {
			break
		}
		runtime.Gosched()
	}
	if reports.Load() != 1 {
		t.Fatalf("%d fault reports, want 1", reports.Load())
	}
	ch.queueDone(nil) // a normal end changes nothing
	snap.Settled(t)
}
