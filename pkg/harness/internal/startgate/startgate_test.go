package startgate

import (
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// A start whose send began first finishes before the abort's send runs: the
// abort cannot land between the "still wanted" check and the write.
func TestAbortWaitsForAStartInProgress(t *testing.T) {
	var g Gate
	inSend := make(chan struct{})
	releaseSend := make(chan struct{})
	var order []string
	var started atomic.Bool
	startDone := make(chan struct{})
	go func() {
		defer close(startDone)
		_, _ = g.Start(func() error {
			started.Store(true)
			close(inSend)
			testwait.Wait(t, releaseSend)
			order = append(order, "start")
			return nil
		})
	}()
	testwait.Wait(t, inSend)
	abortDone := make(chan struct{})
	var abortRan atomic.Bool
	go func() {
		defer close(abortDone)
		g.Abort(func() { abortRan.Store(true); order = append(order, "abort") })
	}()
	// the abort cannot run while the start holds the gate: give it every chance
	for i := 0; i < 2000; i++ {
		runtime.Gosched()
		if abortRan.Load() {
			t.Fatal("the abort ran while a start was in progress")
		}
	}
	close(releaseSend)
	testwait.Wait(t, startDone)
	testwait.Wait(t, abortDone)
	if len(order) != 2 || order[0] != "start" || order[1] != "abort" {
		t.Fatalf("order = %v, want start then abort", order)
	}
}

// After the abort, no start is written.
func TestNoStartAfterAbort(t *testing.T) {
	var g Gate
	g.Abort(func() {})
	ran, err := g.Start(func() error { t.Error("a start ran after the abort"); return nil })
	if ran || err != nil {
		t.Fatalf("ran = %v, err = %v", ran, err)
	}
}

// A start before any abort runs and returns its error.
func TestStartRunsBeforeAnAbort(t *testing.T) {
	var g Gate
	want := testErr("boom")
	ran, err := g.Start(func() error { return want })
	if !ran || err != want {
		t.Fatalf("ran = %v, err = %v", ran, err)
	}
}

type testErr string

func (e testErr) Error() string { return string(e) }
