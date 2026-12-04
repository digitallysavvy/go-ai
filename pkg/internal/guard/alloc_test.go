package guard

import (
	"context"
	"testing"
)

func nop() {}

// goBare is the hand-written form every old helper replaced: one goroutine, one
// defer, the caller's done closure.
func goBare(body func(), done func()) {
	go func() {
		defer func() {
			_ = recover()
			done()
		}()
		body()
	}()
}

func goJoinBare() {
	ch := make(chan struct{})
	goBare(nop, func() { close(ch) })
	<-ch
}

func goJoinGuard() {
	ch := make(chan struct{})
	Go("x", nop, func(*Fault) { close(ch) })
	<-ch
}

// TestGuardC8AllocationBounds: Go adds 0 allocations over the bare form, Call 0,
// CallIsolated at most 4, Worker.Do 0 (the race detector may allocate for
// itself: the bounds are compared in the same binary, and the absolute ones
// carry a fixed allowance under -race).
func TestGuardC8AllocationBounds(t *testing.T) {
	allow := 0.0
	if raceEnabled {
		allow = 1
	}
	bare := testing.AllocsPerRun(200, goJoinBare)
	guarded := testing.AllocsPerRun(200, goJoinGuard)
	t.Logf("Go: bare=%v guard=%v", bare, guarded)
	if guarded > bare {
		t.Errorf("Go adds allocations over the bare form: %v > %v", guarded, bare)
	}
	ctx := context.Background()
	call := testing.AllocsPerRun(200, func() { _ = Call("x", nop) })
	t.Logf("Call: %v", call)
	if call > allow {
		t.Errorf("Call allocates %v", call)
	}
	iso := testing.AllocsPerRun(200, func() { _ = CallIsolated(ctx, "x", nop, nil) })
	t.Logf("CallIsolated: %v", iso)
	if iso > 4+allow {
		t.Errorf("CallIsolated allocates %v (max 4)", iso)
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	isoCtx := testing.AllocsPerRun(200, func() { _ = CallIsolated(cctx, "x", nop, nil) })
	t.Logf("CallIsolated with a cancelable ctx: %v", isoCtx)
	if isoCtx > 4+allow {
		t.Errorf("CallIsolated with ctx allocates %v (max 4)", isoCtx)
	}
	w := NewWorker("w", func(*Fault) {})
	defer w.Close()
	_ = w.Do(nop) // starts the goroutine
	do := testing.AllocsPerRun(200, func() { _ = w.Do(nop) })
	t.Logf("Worker.Do: %v", do)
	if do > allow {
		t.Errorf("Worker.Do allocates %v", do)
	}
	nested := -1.0
	_ = w.Do(func() { nested = testing.AllocsPerRun(100, func() { _ = w.Do(nop) }) }) // the busy path: id lookup, inline
	t.Logf("Worker.Do nested (busy path): %v", nested)
	if nested > allow {
		t.Errorf("a nested Worker.Do allocates %v", nested)
	}
	stopCh := make(chan struct{})
	doUntil := testing.AllocsPerRun(200, func() { _ = w.DoUntil(cctx, stopCh, nop) })
	t.Logf("Worker.DoUntil: %v", doUntil)
	if doUntil > allow {
		t.Errorf("Worker.DoUntil allocates %v", doUntil)
	}
	doCtx := testing.AllocsPerRun(200, func() { _ = w.DoCtx(cctx, nop) })
	t.Logf("Worker.DoCtx: %v", doCtx)
	if doCtx > allow {
		t.Errorf("Worker.DoCtx allocates %v", doCtx)
	}
}

func BenchmarkGuardGo(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		goJoinGuard()
	}
}

func BenchmarkGuardGoBare(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		goJoinBare()
	}
}

func BenchmarkGuardCall(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Call("x", nop)
	}
}

func BenchmarkGuardCallIsolated(b *testing.B) {
	b.ReportAllocs()
	ctx := context.Background()
	for i := 0; i < b.N; i++ {
		_ = CallIsolated(ctx, "x", nop, nil)
	}
}

func BenchmarkGuardWorkerDo(b *testing.B) {
	b.ReportAllocs()
	w := NewWorker("w", nil)
	defer w.Close()
	for i := 0; i < b.N; i++ {
		_ = w.Do(nop)
	}
}

func BenchmarkGuardWorkerDoCtx(b *testing.B) {
	b.ReportAllocs()
	w := NewWorker("w", nil)
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := 0; i < b.N; i++ {
		_ = w.DoCtx(ctx, nop)
	}
}

// BenchmarkGuardWorkerNestedDo is the busy path: Do called from inside the
// worker's own fn finds the worker busy, reads the goroutine id and runs inline.
func BenchmarkGuardWorkerNestedDo(b *testing.B) {
	b.ReportAllocs()
	w := NewWorker("w", nil)
	defer w.Close()
	_ = w.Do(func() {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_ = w.Do(nop)
		}
	})
}

// BenchmarkGuardGoid is the cost of the id lookup alone.
func BenchmarkGuardGoid(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = goid()
	}
}
