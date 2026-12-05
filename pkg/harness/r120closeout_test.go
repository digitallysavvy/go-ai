package harness

import (
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// Round 120 closeout: the deferred release of the checkpoint pin in consumeLoop
// (the adapter's PinCheckpoint release: caller code when the adapter is the
// caller's) runs isolated, once. A panic of any value or a runtime.Goexit in it
// is returned as a fault (the loop's error when it has none) instead of replacing
// the fault the goroutine is unwinding with or ending it; a second call finds
// nothing to release.
func TestR120closeoutReleasePendingStopBoundaryIsolated(t *testing.T) {
	kinds := map[string]func(){
		"none":         func() {},
		"panic-string": func() { panic("release boom") },
		"goexit":       func() { runtime.Goexit() },
	}
	for _, pv := range panicvals.All() {
		v := pv.V
		kinds["panic-"+pv.Name] = func() { panic(v) }
	}
	for name, fire := range kinds {
		t.Run(name, func(t *testing.T) {
			calls := 0
			d := &turnDriver{pendingStopBoundary: &pendingStopBoundary{releaseCheckpoint: func() { calls++; fire() }}}
			f := d.releasePendingStopBoundaryIsolated()
			if name == "none" {
				if f != nil {
					t.Fatalf("fault = %v", f)
				}
			} else if f == nil || (name == "goexit") != (f.Kind == guard.Goexit) {
				t.Fatalf("fault = %v", f)
			}
			if again := d.releasePendingStopBoundaryIsolated(); again != nil || calls != 1 {
				t.Fatalf("second release: fault %v, %d calls; want nothing to release", again, calls)
			}
			if d.pendingStopBoundary != nil {
				t.Fatal("the pending boundary was not cleared")
			}
		})
	}
}
