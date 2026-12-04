package guard

import (
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// TestGuardVerifyGoNilArgs: nil body, nil done, both.
func TestGuardVerifyGoNilArgs(t *testing.T) {
	snap := gosnap.Take()
	got := make(chan *Fault, 1)
	Go("x", nil, func(f *Fault) { got <- f })
	if f := <-got; f == nil || f.Kind != Panic {
		t.Fatalf("nil body: %v", f)
	}
	Go("x", nil, nil)
	end := make(chan struct{})
	Go("x", func() { panic("lost") }, nil) // the documented silent case
	Go("x", func() {}, func(*Fault) { close(end) })
	<-end
	snap.Settled(t)
}

// TestGuardVerifyGoDoneMisbehaves: done that panics, Goexits, or blocks until
// released, after a normal end and after each body fault: done runs once, the
// process lives, the goroutine ends.
func TestGuardVerifyGoDoneMisbehaves(t *testing.T) {
	for _, bk := range []fk{fkNone, fkPanicErr, fkGoexit} {
		for _, dk := range []fk{fkPanicErr, fkPanicNil, fkGoexit, fkPanicStringGoexit, fkNone /* blocks */} {
			snap := gosnap.Take()
			var calls atomic.Int32
			in, gate := make(chan struct{}), make(chan struct{})
			Go("x", func() { fire(bk) }, func(f *Fault) {
				calls.Add(1)
				if msg := matches(f, bk, "x"); msg != "" {
					t.Error(msg)
				}
				if dk == fkNone {
					close(in)
					<-gate
					return
				}
				fire(dk)
			})
			if dk == fkNone {
				<-in
				close(gate)
			}
			snap.Settled(t)
			if calls.Load() != 1 {
				t.Fatalf("done called %d times", calls.Load())
			}
		}
	}
}

// TestGuardVerifyGoChainDeep: a body restarting itself through done 1e4 times
// sequentially: never more than one body alive, no goroutine left.
func TestGuardVerifyGoChainDeep(t *testing.T) {
	snap := gosnap.Take()
	const n = 10000
	var live, maxLive atomic.Int32
	fin := make(chan struct{})
	var step func(i int)
	step = func(i int) {
		Go("x", func() {
			if l := live.Add(1); l > maxLive.Load() {
				maxLive.Store(l)
			}
			if i%97 == 0 {
				runtime.Goexit()
			}
		}, func(*Fault) {
			live.Add(-1)
			if i+1 == n {
				close(fin)
				return
			}
			step(i + 1)
		})
	}
	step(0)
	<-fin
	if maxLive.Load() != 1 {
		t.Fatalf("max live bodies %d", maxLive.Load())
	}
	snap.Settled(t)
}

// TestGuardVerifyGoDeferShapes: a deferred function of the body that panics
// during a panic, that Goexits after recovering, and that Goexits during a
// panic: exactly one done call each, never a process kill.
func TestGuardVerifyGoDeferShapes(t *testing.T) {
	cases := map[string]func(){
		"panic-in-defer-during-panic": func() {
			defer func() { panic("second") }()
			panic("first")
		},
		"goexit-after-recover": func() {
			defer func() { _ = recover(); runtime.Goexit() }()
			panic("x")
		},
		"goexit-in-defer-during-panic": func() {
			defer func() { runtime.Goexit() }()
			panic("x")
		},
		"recovered-panic-is-success": func() {
			defer func() { _ = recover() }()
			panic("x")
		},
	}
	want := map[string]Kind{
		"panic-in-defer-during-panic":  Panic,
		"goexit-after-recover":         Goexit,
		"goexit-in-defer-during-panic": 0, // either: the point is one report
		"recovered-panic-is-success":   0,
	}
	for name, body := range cases {
		snap := gosnap.Take()
		var calls atomic.Int32
		var got atomic.Pointer[Fault]
		fin := make(chan struct{})
		Go("x", body, func(f *Fault) { calls.Add(1); got.Store(f); close(fin) })
		<-fin
		snap.Settled(t)
		if calls.Load() != 1 {
			t.Fatalf("%s: %d reports", name, calls.Load())
		}
		f := got.Load()
		t.Logf("%s -> %v", name, f)
		if k := want[name]; k != 0 && (f == nil || f.Kind != k) {
			t.Fatalf("%s: %v, want kind %v", name, f, k)
		}
		if name == "recovered-panic-is-success" && f != nil {
			t.Fatalf("%v", f)
		}
		if name == "panic-in-defer-during-panic" && f.Text != "second" {
			t.Fatalf("which panic is reported: %q", f.Text)
		}
	}
}

// TestGuardVerifyDoneSeesFaultBeforeRelease (C3, the round-119 P1 shape built on
// the guard API): a waiter released by done always finds the fault recorded
// before it was released, however the body ended.
func TestGuardVerifyDoneSeesFaultBeforeRelease(t *testing.T) {
	snap := gosnap.Take()
	for i := 0; i < 2000; i++ {
		k := []fk{fkNone, fkPanicErr, fkGoexit, fkPanicNil}[i%4]
		var recorded *Fault
		ch := make(chan struct{})
		Go("s", func() { fire(k) }, func(f *Fault) { recorded = f; close(ch) })
		<-ch
		if (recorded != nil) != (k != fkNone) {
			t.Fatalf("%v: a released waiter saw fault=%v", k, recorded)
		}
	}
	snap.Settled(t)
}

// TestGuardVerifyDoneSeesFaultWhileSuspending (the fx "suspend" shape): the owner
// has already moved to "suspending" (it cancelled the body) when the body
// faults; done still receives the fault, not a clean end.
func TestGuardVerifyDoneSeesFaultWhileSuspending(t *testing.T) {
	snap := gosnap.Take()
	var suspending atomic.Bool
	got := make(chan *Fault, 1)
	started, gate := make(chan struct{}), make(chan struct{})
	Go("fx", func() { close(started); <-gate; panic("emit failed") }, func(f *Fault) {
		if !suspending.Load() {
			t.Error("owner state lost")
		}
		got <- f
	})
	<-started
	suspending.Store(true)
	close(gate)
	if f := <-got; f == nil || f.Kind != Panic {
		t.Fatalf("%v", f)
	}
	snap.Settled(t)
}
