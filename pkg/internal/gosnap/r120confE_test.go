package gosnap

import (
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

type confEHolder struct{ _ [64]byte }

// A goroutine that ends only when the runtime runs the cleanup of an object the
// test no longer references (guard.Worker's loop: runtime.AddCleanup) is not a
// leak: Wait must give the collector a chance, or the check flaked on CI
// whenever no GC cycle ran within SettleFor.
func TestWaitCollectsGarbageSoACleanupBoundGoroutineCanEnd(t *testing.T) {
	// After minutes of heavy tests the heap goal is so high that no automatic
	// cycle runs within SettleFor: switch the automatic collector off.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	s := Take()
	quit := make(chan struct{})
	func() {
		h := &confEHolder{}
		runtime.AddCleanup(h, func(q chan struct{}) { close(q) }, quit)
		go func() { <-quit }()
	}()
	if left := s.Wait(10 * time.Second); len(left) != 0 {
		t.Fatalf("a goroutine bound to a garbage object's cleanup was reported as a leak: %v", left)
	}
}
