package ai

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// r113sleepsWaitBlocked returns once at least n goroutines are parked in a
// sync.Cond wait whose stack contains frag. It replaces a sleep that was meant
// to let a reader block before the test wakes it: the scheduler state is
// observed, not guessed. The 30 s limit is a hang net.
func r113sleepsWaitBlocked(t *testing.T, frag string, n int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		count := 0
		for _, g := range strings.Split(string(buf), "\n\n") {
			if strings.Contains(g, frag) && strings.Contains(g, "sync.runtime_notifyListWait") {
				count++
			}
		}
		if count >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutine(s) never blocked in a cond wait at %q", n, frag)
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond) // poll interval of a condition wait
	}
}
