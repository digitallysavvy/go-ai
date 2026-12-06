package guard

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// workerLoops counts the loop goroutines of Workers started since snap that are
// still running, after the dying ones have gone (the replacement of a goroutine
// that ended runs by the time the next Do handed its call off, but the ended
// goroutine may still be unwinding for a moment).
func workerLoops(snap gosnap.Snap) int {
	n := 0
	for i := 0; i < 300; i++ {
		n = 0
		for _, s := range snap.Started() {
			if strings.Contains(s, "(*core).loop") {
				n++
			}
		}
		if n <= 1 {
			return n
		}
		runtime.Gosched()
	}
	return n
}

// TestGuardWorkerKeepsExactlyOneLoopGoroutine (C9, R2-L7 and the invariant of
// round 3): whatever a call does to its goroutine, an open Worker has exactly one
// loop goroutine afterwards, the next call runs on it, and nothing is lost: a
// Goexit, a panic, and the shapes that interleave them (a deferred call that
// panics while a Goexit unwinds, a deferred Goexit while a panic unwinds, each
// nested twice).
func TestGuardWorkerKeepsExactlyOneLoopGoroutine(t *testing.T) {
	for k := fk(1); k < fkCount; k++ {
		snap := gosnap.Take()
		var reports atomic.Int32
		w := NewWorker("w", func(*Fault) { reports.Add(1) })
		ran := 0
		for round := 0; round < 3; round++ {
			var f *Fault
			faultcell.Within(t, k.String()+": the faulted Do did not return", func() { f = w.Do(func() { ran++; fire(k) }) })
			if msg := matches(f, k, "w"); msg != "" {
				t.Fatalf("%v round %d: %s", k, round, msg)
			}
			// the next call must run (a Worker with no goroutine would hang here)
			var next bool
			faultcell.Within(t, k.String()+": the Do after the fault never ran (the Worker lost its goroutine)", func() { _ = w.Do(func() { ran++; next = true }) })
			if !next {
				t.Fatalf("%v round %d: the call after the fault did not run", k, round)
			}
			if n := workerLoops(snap); n != 1 {
				t.Fatalf("%v round %d: %d loop goroutines, want 1", k, round, n)
			}
		}
		if ran != 6 || reports.Load() != 3 {
			t.Errorf("%v: ran %d (want 6), reports %d (want 3)", k, ran, reports.Load())
		}
		w.Close()
		snap.Settled(t)
	}
}

// TestGuardWorkerOneLoopUnderPanicNil: the same invariant with GODEBUG=panicnil=1
// (recover returns nil for panic(nil): a goroutine that goes on must not be
// replaced, a goroutine that ends must), in children that have the setting.
func TestGuardWorkerOneLoopUnderPanicNil(t *testing.T) {
	if os.Getenv(faultcell.Env) == "" {
		t.Setenv("GODEBUG", "panicnil=1")
	}
	cells := []faultcell.Cell{}
	for _, name := range []string{"panic-nil", "goexit", "goexit-then-defer-panic-nil", "panic-nil-then-defer-goexit"} {
		cells = append(cells, faultcell.Cell{Name: name, Run: func(t *testing.T) {
			snap := gosnap.Take()
			w := NewWorker("w", nil)
			defer w.Close()
			fn := map[string]func(){
				"panic-nil":                   func() { panic(nil) },
				"goexit":                      func() { runtime.Goexit() },
				"goexit-then-defer-panic-nil": func() { defer func() { panic(nil) }(); runtime.Goexit() },
				"panic-nil-then-defer-goexit": func() { defer runtime.Goexit(); panic(nil) },
			}[name]
			for i := 0; i < 3; i++ {
				if f := w.Do(fn); f == nil {
					t.Fatalf("round %d: no fault", i)
				}
				if f := w.Do(func() {}); f != nil {
					t.Fatalf("round %d: next Do: %v", i, f)
				}
				if n := workerLoops(snap); n != 1 {
					t.Fatalf("round %d: %d loop goroutines, want 1", i, n)
				}
			}
		}})
	}
	faultcell.RunAll(t, cells)
}

// TestGuardGoexitPanicShapesInEveryForm (R2-L7): each interleaving of a Goexit
// and a panic in deferred calls gives ONE fault of the predicted Kind, never ends
// the process, never hangs, in Go, CallIsolated and Inspect (the Worker and the
// Call hosted by Go are in the models and in the test above).
func TestGuardGoexitPanicShapesInEveryForm(t *testing.T) {
	for k := fkGoexitThenDeferPanic; k < fkCount; k++ {
		snap := gosnap.Take()
		got := make(chan *Fault, 2)
		Go("go", func() { fire(k) }, func(f *Fault) { got <- f })
		if msg := matches(<-got, k, "go"); msg != "" {
			t.Errorf("Go %v: %s", k, msg)
		}
		if msg := matches(CallIsolated(noCtx, "iso", func() { fire(k) }, nil), k, "iso"); msg != "" {
			t.Errorf("CallIsolated %v: %s", k, msg)
		}
		v, f := Inspect(noCtx, "inspect", errBoom, func(error) int { fire(k); return 1 })
		if v != 0 {
			t.Errorf("Inspect %v: value %d with a fault", k, v)
		}
		if msg := matches(f, k, "inspect"); msg != "" {
			t.Errorf("Inspect %v: %s", k, msg)
		}
		snap.Settled(t)
	}
}

// TestGuardInspectWith (the entry point with an argument): the value is passed at
// call time, the read captures nothing, the usual outcomes hold.
func TestGuardInspectWith(t *testing.T) {
	limit := 3
	v, f := InspectWith(noCtx, "x", errBoom, limit, func(e error, n int) bool { return len(e.Error()) > n })
	limit = 100 // a later write by the caller does not reach the helper
	if f != nil || !v || limit != 100 {
		t.Errorf("(%v, %v)", v, f)
	}
	if _, f := InspectWith(noCtx, "x", errBoom, "s", func(e error, s string) int { panic(s) }); f == nil || f.Kind != Panic || f.Text != "s" {
		t.Errorf("fault %v", f)
	}
	called := false
	if v, f := InspectWith(noCtx, "x", nil, 1, func(error, int) int { called = true; return 5 }); called || v != 0 || f != nil {
		t.Errorf("nil error: called=%v v=%d f=%v", called, v, f)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("stop")
	cancel(cause)
	if _, f := InspectWith(ctx, "x", errBoom, 1, func(error, int) int { return 1 }); f == nil || f.Kind != Abandoned || !errors.Is(f, context.Canceled) || !errors.Is(f, cause) {
		t.Errorf("ended ctx: %v", f)
	}
	type pair struct {
		a int
		b string
	}
	if v, _ := InspectWith(noCtx, "x", errBoom, pair{2, "ab"}, func(e error, p pair) int { return p.a + len(p.b) }); v != 4 {
		t.Errorf("struct arg: %d", v)
	}
	iso := testing.AllocsPerRun(200, func() { _ = CallIsolated(noCtx, "x", nop, nil) })
	n := testing.AllocsPerRun(200, func() {
		_, _ = InspectWith(noCtx, "x", errBoom, 1, func(error, int) int { return 1 })
	})
	if n > iso+1 {
		t.Errorf("InspectWith allocates %v, CallIsolated %v (bound +1)", n, iso)
	}
}

// TestGuardErrorTextNeverExceedsTheMax (R2-L8): after the UTF-8 repair too (a bad
// byte becomes three bytes), whatever the text.
func TestGuardErrorTextNeverExceedsTheMax(t *testing.T) {
	texts := map[string]string{
		"bad-bytes-at-max":     strings.Repeat("a\xff", MaxErrorText/2),
		"bad-bytes-over-max":   strings.Repeat("a\xff", MaxErrorText),
		"all-bad":              strings.Repeat("\xff", 2*MaxErrorText),
		"multi-byte-at-border": strings.Repeat("é", MaxErrorText),
		"emoji-and-bad":        strings.Repeat("😀\xfe", MaxErrorText),
		"short-bad":            "a\xffb",
		"exact-max":            strings.Repeat("x", MaxErrorText),
	}
	for name, s := range texts {
		got := ErrorText(noCtx, "x", errors.New(s), "fb")
		if len(got) > MaxErrorText {
			t.Errorf("%s: %d bytes (max %d)", name, len(got), MaxErrorText)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: not valid UTF-8", name)
		}
		if got == "" || got == "fb" {
			t.Errorf("%s: got %q", name, got)
		}
	}
	if got := ErrorText(noCtx, "x", errors.New("a\xffb"), "fb"); got != "a�b" {
		t.Errorf("repair: %q", got)
	}
}

// TestGuardIsolatedCallCarriesNoUnusedState: the per-call hand-over is the base's
// (result channel, state word), nothing that is written and never read.
func TestGuardIsolatedCallCarriesNoUnusedState(t *testing.T) {
	var c isoCall
	if got := int(unsafe.Sizeof(c)); got > 24 {
		t.Errorf("isoCall is %d bytes; the base is 16 (channel pointer, state word): a field that nothing reads costs every call", got)
	}
}

// TestGuardReplacementIsANewGoroutine: the goroutine a Goexit unwound ends, and
// the replacement is another one (a loop nested in the dying goroutine's deferred
// call would grow its stack with every fault and never end).
func TestGuardReplacementIsANewGoroutine(t *testing.T) {
	snap := gosnap.Take()
	w := NewWorker("w", nil)
	faultcell.Within(t, "the faulted calls did not return", func() {
		for i := 0; i < 200; i++ {
			var before, after int64
			_ = w.Do(func() { before = goid(); runtime.Goexit() })
			_ = w.Do(func() { after = goid() })
			if before == after {
				t.Errorf("fault %d: the call after a Goexit ran on the goroutine the Goexit unwound (%d)", i, before)
				return
			}
		}
	})
	for _, s := range snap.Started() {
		if n := strings.Count(s, "(*core).loop("); n > 1 {
			t.Errorf("loop frames nested %d deep in one goroutine", n)
		}
	}
	w.Close()
	snap.Settled(t)
}

// TestGuardWorkerReentryOnReplacement: the replacement goroutine knows its own
// identity, so a Do made from inside a call on it nests (runs at once) instead of
// queueing behind itself. A failure is a named assertion (faultcell.Within), not
// the global timeout.
func TestGuardWorkerReentryOnReplacement(t *testing.T) {
	for k := fk(1); k < fkCount; k++ {
		snap := gosnap.Take()
		w := NewWorker("w", nil)
		faultcell.Within(t, k.String()+": a nested Do on the replacement goroutine did not return (it queued behind its own caller)", func() {
			for i := 0; i < 3; i++ {
				_ = w.Do(func() { fire(k) })
				inner := false
				if f := w.Do(func() { _ = w.Do(func() { inner = true }) }); f != nil || !inner {
					t.Errorf("%v: nested Do on the replacement: f=%v inner=%v", k, f, inner)
					return
				}
			}
		})
		w.Close()
		snap.Settled(t)
	}
}
