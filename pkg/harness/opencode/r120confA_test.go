package opencode

import (
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"testing"
)

// confA: a Goexit out of a start path while the turn is cancel-wired (the
// context fired between wireTurn and markStarted) must still settle the turn:
// tsCancelWired answers evStartFail with done + settleCancel, but failOnPanic
// only fails a turn that is still tsWired.
func TestR120confAFailOnPanicGoexitWhileCancelWired(t *testing.T) {
	g := r116fsmNew(t, tsWired, "")
	g.c.t.fire(evCancel, nil, nil) // tsWired -> tsCancelWired
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer g.c.failOnPanic()
		runtime.Goexit()
	}()
	testwait.Recv(t, ended)
	select {
	case <-g.c.Done():
	default:
		g.c.t.s.mu.Lock()
		st := g.c.t.st
		g.c.t.s.mu.Unlock()
		t.Fatalf("the turn was not settled after a Goexit of the start path (state %v)", st)
	}
}

// the same start path faulting with a panic settles the cancel-wired turn.
func TestR120confAFailOnPanicPanicWhileCancelWired(t *testing.T) {
	g := r116fsmNew(t, tsWired, "")
	g.c.t.fire(evCancel, nil, nil)
	func() {
		defer func() { _ = recover() }()
		defer g.c.failOnPanic()
		panic("boom")
	}()
	select {
	case <-g.c.Done():
	default:
		t.Fatal("not settled after a panic")
	}
}
