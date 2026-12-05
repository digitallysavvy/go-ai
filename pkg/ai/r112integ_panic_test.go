package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// A panic or error value the caller built may contain itself: turning it
// into an error must not format it with fmt (which recurses until the stack
// overflows, a fatal error no recover catches).
func TestR112integCyclicPanicValuesBecomeErrors(t *testing.T) {
	cyc := map[string]any{}
	cyc["self"] = cyc
	sl := []any{nil}
	sl[0] = sl
	for name, v := range map[string]any{"cyclic map": cyc, "cyclic slice": sl, "uncomparable": []int{1}} {
		done := make(chan string, 2)
		go func() {
			done <- uiFaultError(guard.Call("t", func() { panic(v) })).Error()
			done <- providerToolResultError(v).Error()
		}()
		for i := 0; i < 2; i++ {
			select {
			case s := <-done:
				if name != "uncomparable" && !strings.Contains(s, "circular") {
					t.Errorf("%s: text %q", name, s)
				}
			case <-time.After(time.Minute): // hang net only
				t.Fatalf("%s: no result", name)
			}
		}
	}
}
