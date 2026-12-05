package claudecode

import (
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Round 120: the process Wait goroutine is rooted in guard.Go and the channel
// that releases the teardown is closed by the guard's done, after the fault is
// known. Every kind of Wait (a normal return, a panic, runtime.Goexit) releases
// the teardown and leaves no goroutine behind.
func TestR120mharnessProcWaitEndsEveryWayWithNoGoroutineLeft(t *testing.T) {
	for name, do := range map[string]func(){"return": func() {}, "panic": func() { panic("r120") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			done := make(chan struct{})
			go func() { defer close(done); waitForProcOrTimeout(r119waitProc{do: do}, time.Minute) }()
			select {
			case <-done:
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("HANG")
			}
			snap.Settled(t)
		})
	}
}
