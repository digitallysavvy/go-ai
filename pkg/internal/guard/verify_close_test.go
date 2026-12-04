package guard

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// The coordinator's Close contract: Close returns promptly and never waits;
// from its beginning every call whose fn has not started returns Canceled /
// ErrStopped (queued and later calls alike, without waiting for the call in
// flight); the call in flight runs to its end and its caller gets the real
// result; a fault is reported once; CloseWait waits for no fn to run.

// TestGuardVerifyCloseNeverWaitsAndKeepsTheRealResult: a stuck call in flight;
// Close returns; later calls of every form return at once; the in-flight
// caller gets its own fault (not Canceled), reported once.
func TestGuardVerifyCloseNeverWaitsAndKeepsTheRealResult(t *testing.T) {
	for _, k := range []fk{fkNone, fkPanicErr, fkGoexit} {
		snap := gosnap.Take()
		var reports atomic.Int32
		w := NewWorker("w", func(*Fault) { reports.Add(1) })
		in, gate := make(chan struct{}), make(chan struct{})
		resA := make(chan *Fault, 1)
		go func() { resA <- w.Do(func() { close(in); <-gate; fire(k) }) }()
		<-in
		w.Close() // returns although fn is stuck
		w.Close()
		fn := func() { t.Error("ran after Close") }
		for name, f := range map[string]*Fault{
			"Do": w.Do(fn), "DoCtx": w.DoCtx(context.Background(), fn), "DoUntil": w.DoUntil(nil, nil, fn), //nolint:staticcheck
		} {
			if !isStopped(f) {
				t.Errorf("%v %s: %v", k, name, f)
			}
		}
		close(gate)
		if msg := matches(<-resA, k, "w"); msg != "" {
			t.Fatalf("%v: in-flight caller: %s", k, msg)
		}
		if err := w.CloseWait(nil); err != nil { //nolint:staticcheck
			t.Fatal(err)
		}
		want := int32(1)
		if k == fkNone {
			want = 0
		}
		if reports.Load() != want {
			t.Fatalf("%v: reports %d", k, reports.Load())
		}
		snap.Settled(t)
	}
}

// TestGuardVerifyCloseWait: waits for the in-flight fn and its report; ctx ends
// the wait with its cause; nested (fn, report) returns nil at once; nil and
// zero Workers return nil.
func TestGuardVerifyCloseWait(t *testing.T) {
	snap := gosnap.Take()
	var ended, reported atomic.Bool
	w := NewWorker("w", func(*Fault) { reported.Store(true) })
	in, gate := make(chan struct{}), make(chan struct{})
	resA := make(chan *Fault, 1)
	go func() {
		resA <- w.Do(func() { defer ended.Store(true); close(in); <-gate; panic("x") })
	}()
	<-in
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.CloseWait(ctx); err != context.Canceled {
		t.Fatalf("ctx ended: %v", err)
	}
	if ended.Load() {
		t.Fatal("test setup")
	}
	waited := make(chan error, 1)
	go func() { waited <- w.CloseWait(nil) }() //nolint:staticcheck
	close(gate)
	if err := <-waited; err != nil {
		t.Fatal(err)
	}
	if !ended.Load() || !reported.Load() {
		t.Fatalf("CloseWait returned before the in-flight fn ended (%v) and was reported (%v)", ended.Load(), reported.Load())
	}
	if f := <-resA; f == nil || f.Kind != Panic {
		t.Fatalf("in-flight caller: %v", f)
	}

	// nested: from fn and from report, no deadlock
	var inFn, inReport error = context.Canceled, context.Canceled
	w2 := NewWorker("w", func(*Fault) { inReport = nil; inReport = w2lazy.CloseWait(nil) })
	w2lazy = w2
	_ = w2.Do(func() { inFn = w2.CloseWait(nil) })
	if inFn != nil {
		t.Fatalf("from fn: %v", inFn)
	}
	w3 := NewWorker("w", func(*Fault) { inReport = w3lazy.CloseWait(nil) })
	w3lazy = w3
	if f := w3.Do(func() { panic("x") }); f == nil || inReport != nil {
		t.Fatalf("from report: %v %v", f, inReport)
	}
	var nilW *Worker
	var zero Worker
	if nilW.CloseWait(nil) != nil || zero.CloseWait(nil) != nil { //nolint:staticcheck
		t.Fatal("nil / zero")
	}
	snap.Settled(t)
}

var w2lazy, w3lazy *Worker

// TestGuardVerifyCloseMatrix: N producers x fault kinds x forms, with Close or
// CloseWait (also from inside fn and report) at a seeded point, a stuck first
// call on some seeds. Every call returns; fn runs at most once per call; a call
// that began after Close returned never runs; every fault of a started fn is
// reported exactly once; after CloseWait returns no fn is running and every
// started fn's fault has been reported; the stuck call's caller gets its real
// result.
func TestGuardVerifyCloseMatrix(t *testing.T) {
	kinds := [...]fk{fkNone, fkPanicErr, fkGoexit, fkNone, fkPanicNil, fkGoexit, fkPanicStringGoexit}
	for seed := 0; seed < 400; seed++ {
		snap := gosnap.Take()
		var reports, faulted, running atomic.Int32
		var w *Worker
		reportClose := seed%7 == 3
		w = NewWorker("w", func(*Fault) {
			reports.Add(1)
			if reportClose {
				_ = w.CloseWait(nil)
			}
		})
		stuck := seed%3 == 0
		gate := make(chan struct{})
		stuckIn := make(chan struct{})
		var stuckRes chan *Fault
		if stuck {
			stuckRes = make(chan *Fault, 1)
			go func() {
				stuckRes <- w.Do(func() {
					running.Add(1)
					defer running.Add(-1)
					faulted.Add(1)
					close(stuckIn)
					<-gate
					fire(fkPanicErr)
				})
			}()
			<-stuckIn
		}
		const producers, per = 4, 6
		closeAt := int32(seed%(producers*per)) + 1
		var calls atomic.Int32
		var closeReturned atomic.Bool
		how := seed % 4 // 0 Close, 1 CloseWait(nil) (only when not stuck), 2 Close inside a fn, 3 CloseWait(ctx done)
		if stuck && (how == 1 || how == 2) {
			how = 0 // a stuck call: the closer must not wait for it, nor can a fn close
		}
		var once sync.Once
		doClose := func() {
			switch how {
			case 0, 2:
				w.Close()
			case 1:
				_ = w.CloseWait(nil) //nolint:staticcheck
				if running.Load() != 0 {
					t.Errorf("seed %d: CloseWait returned with %d fn running", seed, running.Load())
				}
			case 3:
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				_ = w.CloseWait(ctx)
			}
			closeReturned.Store(true)
		}
		var wg sync.WaitGroup
		if stuck { // nothing completes behind the stuck call: a closer of its own
			wg.Add(1)
			go func() { defer wg.Done(); once.Do(doClose) }()
		}
		for p := 0; p < producers; p++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < per; i++ {
					k := kinds[(p*5+i+seed)%len(kinds)]
					after := closeReturned.Load()
					ran := 0
					fn := func() {
						ran++
						running.Add(1)
						defer running.Add(-1)
						if k != fkNone {
							faulted.Add(1)
						}
						if how == 2 && p == 0 && i == 0 {
							once.Do(doClose)
						}
						fire(k)
					}
					var f *Fault
					switch (p + i + seed) % 3 {
					case 0:
						f = w.Do(fn)
					case 1:
						f = w.DoCtx(context.Background(), fn)
					default:
						f = w.DoUntil(nil, nil, fn) //nolint:staticcheck
					}
					if ran > 1 || (after && ran != 0) {
						t.Errorf("seed %d: ran=%d after=%v", seed, ran, after)
					}
					if ran == 0 && !isStopped(f) {
						t.Errorf("seed %d: not run and %v", seed, f)
					}
					if ran == 1 {
						if msg := matches(f, k, "w"); msg != "" {
							t.Errorf("seed %d: %s", seed, msg)
						}
					}
					if calls.Add(1) == closeAt && how != 2 {
						once.Do(doClose)
					}
				}
			}()
		}
		wg.Wait()
		once.Do(doClose)
		if stuck {
			close(gate)
			if f := <-stuckRes; f == nil || f.Kind != Panic {
				t.Fatalf("seed %d: the stuck call's caller got %v", seed, f)
			}
		}
		if err := w.CloseWait(nil); err != nil { //nolint:staticcheck
			t.Fatal(err)
		}
		if running.Load() != 0 || reports.Load() != faulted.Load() {
			t.Fatalf("seed %d: running %d, faulted %d, reports %d", seed, running.Load(), faulted.Load(), reports.Load())
		}
		snap.Settled(t)
	}
}
