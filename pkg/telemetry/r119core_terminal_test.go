package telemetry

import (
	"context"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// Round 119 sweep "terminal state published before the fault is recorded":
// the body has its own defers (which publish a terminal flag) and faults after
// its last real event. a guarded call never reports completion for a faulted body.
func TestR119coreCallCallerFaultAfterOwnDefersIsNotCompletion(t *testing.T) {
	for _, kind := range []string{"none", "panic", "goexit"} {
		published := false
		ok := guard.CallIsolated(context.Background(), "t", func() {
			defer func() { published = true }() // the body's own terminal publish
			result := 1                         // the last real event
			_ = result
			switch kind {
			case "panic":
				panic("r119")
			case "goexit":
				runtime.Goexit()
			}
		}, nil) == nil
		if !published {
			t.Errorf("%s: the body's defers did not run", kind)
		}
		if ok != (kind == "none") {
			t.Errorf("%s: completed = %v", kind, ok)
		}
	}
}
