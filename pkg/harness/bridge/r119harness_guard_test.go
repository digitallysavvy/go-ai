package bridge

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Channel.guard (round 119): the runner goroutines are reused; a panic is the
// call's error and the runner lives on; a Goexit is the call's error and ends
// that runner only; a call from inside a call takes another runner (no
// self-wait); after the pool stops every call still works (isolatedCall).
func TestR119harnessGuardRunnersEveryFaultEveryDepth(t *testing.T) {
	cases := 0
	for _, fault := range []string{"none", "panic", "goexit", "panic-nil"} {
		for depth := 0; depth <= 3; depth++ {
			for _, stopped := range []bool{false, true} {
				for rounds := 1; rounds <= 3; rounds++ {
					cases++
					c := NewChannel(ChannelOptions{})
					if stopped {
						c.runners.stop()
					}
					for r := 0; r < rounds; r++ {
						ran := 0
						var innerErr error // the fault happens at the innermost level: that call's error
						var nest func(d int)
						nest = func(d int) {
							ran++
							if d < depth {
								if err := c.guard("inner", func() { nest(d + 1) }); err != nil {
									innerErr = err
								}
								return
							}
							switch fault {
							case "panic":
								panic("boom")
							case "panic-nil":
								panic(nil)
							case "goexit":
								runtime.Goexit()
							}
						}
						err := c.guard("outer", func() { nest(0) })
						name := fmt.Sprintf("%s/depth%d/stopped=%v/round%d", fault, depth, stopped, r)
						if ran != depth+1 {
							t.Errorf("%s: ran %d levels, want %d", name, ran, depth+1)
						}
						if depth > 0 { // the innermost call carries the fault, the outer ones return normally
							if err != nil {
								t.Errorf("%s: outer call failed: %v", name, err)
							}
							err = innerErr
						}
						switch fault {
						case "none":
							if err != nil {
								t.Errorf("%s: %v", name, err)
							}
						case "goexit":
							if err == nil || !strings.Contains(err.Error(), "runtime.Goexit") {
								t.Errorf("%s: error %v", name, err)
							}
						default:
							if err == nil || !strings.Contains(err.Error(), "panicked") {
								t.Errorf("%s: error %v", name, err)
							}
						}
					}
					c.runners.stop()
				}
			}
		}
	}
	t.Logf("r119harness guard runners: %d cases", cases)
}

// The idle runners are bounded and end with the pool: no goroutine is left.
func TestR119harnessGuardRunnersEndWithTheChannel(t *testing.T) {
	// By identity, not by runtime.NumGoroutine: a whole-process count also moves
	// with goroutines of earlier tests still winding down, and a stopped
	// worker's goroutine ends just after CloseWait returns, so it is polled
	// (bounded) instead of spun on with Gosched. The garbage collector is off
	// for the test: a Worker that stop dropped without closing would otherwise
	// be ended by its runtime cleanup while the check polls, and the check must
	// see that stop itself ends every idle Worker.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	snap := gosnap.Take()
	for i := 0; i < 20; i++ {
		c := NewChannel(ChannelOptions{})
		for j := 0; j < 50; j++ {
			_ = c.guard("x", func() {})
		}
		var nest func(d int)
		nest = func(d int) {
			if d < 8 {
				_ = c.guard("n", func() { nest(d + 1) })
			}
		}
		nest(0)
		if n := len(c.runners.idle); n > maxIdleRunners {
			t.Fatalf("%d idle runners, max %d", n, maxIdleRunners)
		}
		c.runners.stop()
	}
	if left := snap.Wait(3 * time.Second); len(left) > 0 {
		t.Fatalf("%d goroutine(s) left after the pools stopped:\n%s", len(left), strings.Join(left, "\n\n"))
	}
}
