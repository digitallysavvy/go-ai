package harness

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

type r121isErr struct {
	method string
	fire   func()
}

func (e *r121isErr) hit(m string) {
	if e.method == m {
		e.fire()
	}
}
func (e *r121isErr) Error() string { e.hit("Error"); return "adapter error" }
func (e *r121isErr) Is(error) bool { e.hit("Is"); return false }
func (e *r121isErr) As(any) bool   { e.hit("As"); return false }
func (e *r121isErr) Unwrap() error { e.hit("Unwrap"); return nil }

// The log-only test "is this error the turn's own cancel" reads a caller
// adapter's error: a fault of any kind in any method of it is "not the own
// cancel" (the error is logged, the turn settles with it), never a panic out of
// the turn goroutine or a lost result.
func TestR121harnessL3OwnCancelReadFaultMatrix(t *testing.T) {
	faults := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		faults = append(faults, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, f := range faults {
		for _, m := range []string{"Error", "Is", "As", "Unwrap"} {
			f, m := f, m
			cells = append(cells, faultcell.Cell{Name: f.Name + "/" + m, Run: func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				d := &turnDriver{ctx: ctx}
				faultcell.Within(t, "endedByOwnCancel", func() {
					if d.endedByOwnCancel(&r121isErr{method: m, fire: f.Fire}) {
						t.Error("a faulting error counted as the turn's own cancel")
					}
				})
			}})
		}
	}
	faultcell.RunAll(t, cells)
}

func TestR121harnessL3OwnCancelRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &turnDriver{ctx: ctx}
	if d.endedByOwnCancel(context.Canceled) {
		t.Fatal("live context")
	}
	cancel()
	if !d.endedByOwnCancel(fmt.Errorf("wrap: %w", context.Canceled)) {
		t.Fatal("the turn's own cancel was not recognised")
	}
	if d.endedByOwnCancel(fmt.Errorf("other")) {
		t.Fatal("another error recognised")
	}
}

type r121blockingIs struct{ entered, release chan struct{} }

func (e r121blockingIs) Error() string { return "blocking" }
func (e r121blockingIs) Is(error) bool {
	select {
	case e.entered <- struct{}{}:
	default:
	}
	<-e.release
	return true
}

// A read of an adapter error that does not end is bounded: the turn goes on
// with its own error ("not the own cancel") instead of waiting for it, and the
// helper ends once released.
func TestR121harnessL3OwnCancelReadIsBounded(t *testing.T) {
	snap := gosnap.Take()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := &turnDriver{ctx: ctx, ownCancelBound: time.Millisecond}
	e := r121blockingIs{make(chan struct{}, 1), make(chan struct{})}
	got := make(chan bool, 1)
	go func() { got <- d.endedByOwnCancel(e) }()
	if own, _ := testwait.Recv(t, got); own {
		t.Fatal("a read that did not end counted as the turn's own cancel")
	}
	testwait.Recv(t, e.entered)
	close(e.release)
	snap.Settled(t)
}
