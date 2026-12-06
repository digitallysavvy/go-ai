package opencode

import (
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Round 120 closeout: a runtime.Goexit out of a Do* start path (a model
// transform that calls t.FailNow) fails the turn like a panic does; before, the
// recover in failOnPanic did not see it and the turn stayed wired for ever.
func TestR120closeoutFailOnPanicSeesAGoexit(t *testing.T) {
	g := r116fsmNew(t, tsWired, "")
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer g.c.failOnPanic()
		runtime.Goexit()
	}()
	testwait.Recv(t, ended)
	select {
	case <-g.c.Done():
	case <-time.After(5 * time.Second): // failure net only
		t.Fatal("the turn was not failed after a Goexit of the start path")
	}
	if err := g.c.Err(); err == nil || !strings.Contains(err.Error(), "runtime.Goexit") {
		t.Fatalf("Err = %v", err)
	}
}

// A start path that returned normally (markStarted fired) is not failed.
func TestR120closeoutFailOnPanicLeavesAStartedTurn(t *testing.T) {
	g := r116fsmNew(t, tsWired, "")
	func() {
		defer g.c.failOnPanic()
		g.c.markStarted()
	}()
	select {
	case <-g.c.Done():
		t.Fatalf("a started turn was failed: %v", g.c.Err())
	default:
	}
}
