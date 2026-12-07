package guard

import (
	"context"
	"math/rand"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// TestGuardVerifyIsolatedPreCancelled: a done ctx means fn does not run (an
// approval function must never run a tool after ctx is done), the result is a
// Canceled fault carrying the cause, late is not called.
func TestGuardVerifyIsolatedPreCancelled(t *testing.T) {
	snap := gosnap.Take()
	cause := context.Canceled
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	var late atomic.Int32
	f := CallIsolated(ctx, "approve", func() { t.Error("fn ran after ctx was done") }, func(*Fault) { late.Add(1) })
	if f == nil || f.Kind != Canceled || f.What != "approve" || f.Err != cause {
		t.Fatalf("%v", f)
	}
	snap.Settled(t)
	if late.Load() != 0 {
		t.Fatal("late called")
	}
}

// TestGuardVerifyIsolatedNilArgs: nil ctx, nil fn, empty what, nil late.
func TestGuardVerifyIsolatedNilArgs(t *testing.T) {
	snap := gosnap.Take()
	if f := CallIsolated(nil, "", func() {}, nil); f != nil { //nolint:staticcheck // intentionally testing nil context handling
		t.Fatal(f)
	}
	if f := CallIsolated(nil, "", nil, nil); f == nil || f.Kind != Panic { //nolint:staticcheck // intentionally testing nil context handling
		t.Fatalf("nil fn: %v", f)
	}
	if f := Call("", nil); f == nil || f.Kind != Panic {
		t.Fatalf("Call nil fn: %v", f)
	}
	if f := NewWorker("", nil).Do(nil); f == nil || f.Kind != Panic {
		t.Fatalf("Do nil fn: %v", f)
	}
	snap.Settled(t)
}

// TestGuardVerifyIsolatedCtxRace: seeded races of ctx ending before the start
// of fn, while it runs, and at the instant it returns, for every fn kind.
// Invariants: a result is either fn's own fault (ctx not done on arrival) or
// Canceled; late is called exactly once iff fn faulted and the result is not fn's
// own; never for a normal return; never after a returned result of fn.
func TestGuardVerifyIsolatedCtxRace(t *testing.T) {
	kinds := [...]fk{fkNone, fkPanicErr, fkPanicNil, fkGoexit, fkPanicStringGoexit}
	rng := rand.New(rand.NewSource(120))
	snap := gosnap.Take()
	const n = 10000
	var totalLate atomic.Int32
	wantLate := int32(0)
	for i := 0; i < n; i++ {
		k := kinds[rng.Intn(len(kinds))]
		when := rng.Intn(4) // 0 before call, 1 in fn at start, 2 in fn just before it ends, 3 by a canceller concurrent with the call
		ctx, cancel := context.WithCancel(context.Background())
		lateCh := make(chan struct{}, 4)
		late := func(f *Fault) {
			if f == nil || f.Kind == Canceled {
				t.Error("late got", f)
			}
			totalLate.Add(1)
			lateCh <- struct{}{}
		}
		var ran atomic.Bool
		started := make(chan struct{})
		fn := func() {
			ran.Store(true)
			close(started)
			if when == 1 || when == 2 {
				cancel()
			}
			fire(k)
		}
		if when == 0 {
			cancel()
		}
		var wg sync.WaitGroup
		if when == 3 {
			wg.Add(1)
			go func() { defer wg.Done(); <-started; cancel() }()
		}
		f := CallIsolated(ctx, "x", fn, late)
		cancel()
		if when == 3 && !ran.Load() {
			// canceller waits for started: release it so the test ends
			close(started)
		}
		wg.Wait()
		switch {
		case when == 0:
			if ran.Load() || f == nil || f.Kind != Canceled {
				t.Fatalf("pre: ran=%v %v", ran.Load(), f)
			}
		case f != nil && f.Kind == Canceled:
			if k != fkNone {
				<-lateCh // exactly one is owed
				wantLate++
			}
		default: // fn's own result
			if msg := matches(f, k, "x"); msg != "" {
				t.Fatalf("seed %d: %s", i, msg)
			}
		}
	}
	snap.Settled(t) // every helper and late goroutine has ended: no late beyond the owed ones
	if totalLate.Load() != wantLate {
		t.Fatalf("late called %d times, owed %d (a duplicate or a call for a returned result)", totalLate.Load(), wantLate)
	}
}

// TestGuardVerifyIsolatedLateMisbehaves: late that panics, calls Goexit or
// blocks until released never keeps the caller (already gone) or anything else
// stuck, on both delivery paths (abandoned helper and arrival with a done ctx).
func TestGuardVerifyIsolatedLateMisbehaves(t *testing.T) {
	for _, lk := range []fk{fkPanicErr, fkGoexit, fkNone /* blocks */} {
		for _, path := range []string{"abandoned", "arrival"} {
			snap := gosnap.Take()
			ctx, cancel := context.WithCancel(context.Background())
			inLate, gate := make(chan struct{}), make(chan struct{})
			late := func(*Fault) {
				if lk == fkNone {
					close(inLate)
					<-gate
					return
				}
				fire(lk)
			}
			var f *Fault
			if path == "abandoned" {
				fnGate := make(chan struct{})
				started := make(chan struct{})
				resCh := make(chan *Fault, 1)
				go func() {
					resCh <- CallIsolated(ctx, "x", func() { close(started); <-fnGate; panic("late fault") }, late)
				}()
				<-started
				cancel()
				f = <-resCh
				close(fnGate)
			} else {
				cancel()
				c := &isoCall{res: make(chan *Fault, 1)}
				c.state.Store(isoDelivered)
				c.res <- &Fault{What: "x", Kind: Panic, Text: "t"}
				f = await(ctx, "x", late, c, ctx.Done())
			}
			if f == nil || f.Kind != Canceled {
				t.Fatalf("%v %s: %v", lk, path, f)
			}
			if lk == fkNone {
				<-inLate
				close(gate)
			}
			snap.Settled(t)
		}
	}
}

// TestGuardVerifyIsolatedFnNeverReturns: the call returns on ctx; the helper
// stays until fn is released (by design); nothing else is stuck.
func TestGuardVerifyIsolatedFnNeverReturns(t *testing.T) {
	snap := gosnap.Take()
	ctx, cancel := context.WithCancel(context.Background())
	started, gate := make(chan struct{}), make(chan struct{})
	go func() { <-started; cancel() }()
	if f := CallIsolated(ctx, "x", func() { close(started); <-gate }, nil); f == nil || f.Kind != Canceled {
		t.Fatal(f)
	}
	if len(snap.Started()) == 0 {
		t.Fatal("the helper of a never-returning fn should still be there (documented leak)")
	}
	close(gate)
	snap.Settled(t)
}

// TestGuardVerifyIsolatedSequentialOrderUnderCancel: consecutive CallIsolated
// of one goroutine with a live ctx never overlap.
func TestGuardVerifyIsolatedSequentialNoOverlap(t *testing.T) {
	snap := gosnap.Take()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var in atomic.Int32
	for i := 0; i < 500; i++ {
		_ = CallIsolated(ctx, "x", func() {
			if in.Add(1) != 1 {
				t.Error("overlap")
			}
			defer in.Add(-1)
			if i%3 == 0 {
				runtime.Goexit()
			}
		}, nil)
		if in.Load() != 0 {
			t.Fatal("fn still running after CallIsolated returned its result")
		}
	}
	snap.Settled(t)
}
