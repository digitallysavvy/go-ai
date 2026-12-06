package guard

import (
	"context"
	"errors"
	"math/rand/v2"
	"regexp"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// goDone runs Go and returns the fault done saw, with the number of done calls
// (read after done returned: a second call is caught by the model test's
// counters and by TestGuardC2).
func goDone(what string, body func()) (*Fault, int) {
	res := make(chan *Fault, 2)
	Go(what, body, func(f *Fault) { res <- f })
	f := <-res
	return f, len(res) + 1
}

// TestGuardC1Kinds: every fault kind in every form becomes one *Fault with the
// predicted Kind and Text; a normal return is never a fault.
func TestGuardC1Kinds(t *testing.T) {
	snap := gosnap.Take()
	for k := fk(0); k < fkCount; k++ {
		k := k
		t.Run("Go/"+k.String(), func(t *testing.T) {
			f, _ := goDone("site", func() { fire(k) })
			if msg := matches(f, k, "site"); msg != "" {
				t.Fatal(msg)
			}
		})
		t.Run("Call/"+k.String(), func(t *testing.T) {
			if k.goexits() {
				// A Goexit in Call ends the host goroutine; the host's Go reports it.
				var got *Fault
				sawAfter := false
				f, _ := goDone("host", func() {
					got = Call("inner", func() { fire(k) })
					sawAfter = true
				})
				if got != nil || sawAfter {
					t.Fatalf("Call survived a Goexit: got=%v after=%v", got, sawAfter)
				}
				if msg := matches(f, k.hostKind(), "host"); msg != "" {
					t.Fatal(msg)
				}
				return
			}
			if msg := matches(Call("inner", func() { fire(k) }), k, "inner"); msg != "" {
				t.Fatal(msg)
			}
		})
		t.Run("CallIsolated/"+k.String(), func(t *testing.T) {
			if msg := matches(CallIsolated(context.Background(), "inner", func() { fire(k) }, nil), k, "inner"); msg != "" {
				t.Fatal(msg)
			}
		})
		t.Run("Worker/"+k.String(), func(t *testing.T) {
			var rep []*Fault
			w := NewWorker("wk", func(f *Fault) { rep = append(rep, f) })
			defer w.Close()
			got := w.Do(func() { fire(k) })
			if msg := matches(got, k, "wk"); msg != "" {
				t.Fatal(msg)
			}
			if k == fkNone {
				if len(rep) != 0 {
					t.Fatalf("a normal return was reported: %v", rep)
				}
				return
			}
			if len(rep) != 1 || rep[0] != got {
				t.Fatalf("reports=%v, want exactly the returned fault", rep)
			}
		})
	}
	snap.Settled(t)
}

func TestGuardFaultErrorText(t *testing.T) {
	f := &Fault{What: "src", Kind: Panic, Text: "x"}
	if f.Error() != "src panicked: x" {
		t.Fatal(f.Error())
	}
	g := &Fault{What: "src", Kind: Goexit}
	if g.Error() != "src ended its goroutine (runtime.Goexit) without returning" {
		t.Fatal(g.Error())
	}
	c := CallIsolated(func() context.Context { c, cancel := context.WithCancel(context.Background()); cancel(); return c }(), "src", func() { t.Error("ran") }, nil)
	if c.Kind != Canceled || !errors.Is(c, context.Canceled) || c.Error() != "src: context canceled" {
		t.Fatalf("%#v %v", c, c)
	}
}

// TestGuardC2ExactlyOnce: done once for a fault and for a normal return; the
// report of a Worker once per fault, never for a normal return, and never two
// at once.
func TestGuardC2ExactlyOnce(t *testing.T) {
	for k := fk(0); k < fkCount; k++ {
		var calls, inside atomic.Int32
		fin := make(chan struct{})
		Go("s", func() { fire(k) }, func(*Fault) {
			if inside.Add(1) != 1 {
				t.Error("done ran concurrently with itself")
			}
			calls.Add(1)
			inside.Add(-1)
			close(fin)
		})
		<-fin
		if calls.Load() != 1 {
			t.Fatalf("%v: done called %d times", k, calls.Load())
		}
	}
	var reports, in atomic.Int32
	w := NewWorker("w", func(*Fault) {
		if in.Add(1) != 1 {
			t.Error("report ran concurrently with itself")
		}
		reports.Add(1)
		in.Add(-1)
	})
	defer w.Close()
	var wg sync.WaitGroup
	faults := 0
	for k := fk(0); k < fkCount; k++ {
		if k != fkNone {
			faults += 3
		}
		for i := 0; i < 3; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); _ = w.Do(func() { fire(k) }) }()
		}
	}
	wg.Wait()
	if int(reports.Load()) != faults {
		t.Fatalf("reports=%d want %d", reports.Load(), faults)
	}
}

// TestGuardC3DoneSeesTheFault: the terminal publish is done's; a consumer
// released by it always reads the fault of a body that faulted, even when the
// body's own defers ran first (the shape of the round-119 flaws P1 and P7).
func TestGuardC3DoneSeesTheFault(t *testing.T) {
	for k := fk(1); k < fkCount; k++ {
		for i := 0; i < 50; i++ {
			var state struct {
				sync.Mutex
				fault *Fault
				eof   bool
			}
			released := make(chan struct{})
			bodyDefers := false
			Go("s", func() {
				defer func() { bodyDefers = true }()
				fire(k)
			}, func(f *Fault) {
				if !bodyDefers {
					t.Error("done ran before the body's defers")
				}
				state.Lock()
				state.fault, state.eof = f, true
				state.Unlock()
				close(released)
			})
			<-released
			state.Lock()
			f, eof := state.fault, state.eof
			state.Unlock()
			if !eof || f == nil {
				t.Fatalf("%v: consumer saw a clean end (fault=%v)", k, f)
			}
		}
	}
}

// TestGuardC4FaultInDoneAndReport: a fault inside done or report is swallowed,
// does not end the process, and (Worker) neither keeps Do from returning nor
// stops the next Do.
func TestGuardC4FaultInDoneAndReport(t *testing.T) {
	snap := gosnap.Take()
	for _, df := range []fk{fkPanicErr, fkPanicNil, fkPanicErrorPanics, fkGoexit} {
		for _, bodyFault := range []fk{fkNone, fkPanicString, fkGoexit} {
			released := make(chan struct{})
			var got *Fault
			Go("s", func() { fire(bodyFault) }, func(f *Fault) {
				got = f
				close(released)
				fire(df)
			})
			<-released
			if msg := matches(got, bodyFault, "s"); msg != "" {
				t.Fatalf("done=%v body=%v: %s", df, bodyFault, msg)
			}
		}
	}
	for _, rf := range []fk{fkNone, fkPanicErr, fkPanicNil, fkPanicErrorPanics, fkGoexit, fkPanicStringGoexit} {
		for _, bodyFault := range []fk{fkPanicString, fkGoexit} {
			var reports int
			w := NewWorker("w", func(*Fault) { reports++; fire(rf) })
			f := w.Do(func() { fire(bodyFault) })
			if msg := matches(f, bodyFault, "w"); msg != "" {
				t.Fatalf("report=%v body=%v: %s", rf, bodyFault, msg)
			}
			ran := false
			if w.Do(func() { ran = true }) != nil || !ran {
				t.Fatalf("report=%v body=%v: the next Do did not run", rf, bodyFault)
			}
			f = w.Do(func() { fire(bodyFault) })
			if msg := matches(f, bodyFault, "w"); msg != "" {
				t.Fatalf("second: %s", msg)
			}
			if reports != 2 {
				t.Fatalf("reports=%d want 2", reports)
			}
			w.Close()
		}
	}
	snap.Settled(t)
}

// TestGuardC6Reentry: caller code calls back into guarded calls, into its own
// Worker and into Close, from the body, from done and from report.
func TestGuardC6Reentry(t *testing.T) {
	snap := gosnap.Take()
	// Go inside Go inside Call inside CallIsolated.
	out := make(chan string, 1)
	Go("outer", func() {
		f := CallIsolated(context.Background(), "iso", func() {
			_ = Call("call", func() {
				inner := make(chan *Fault, 1)
				Go("inner", func() { fire(fkGoexit) }, func(f *Fault) { inner <- f })
				if f := <-inner; f == nil || f.Kind != Goexit || f.What != "inner" {
					t.Errorf("inner: %v", f)
				}
			})
		}, nil)
		if f != nil {
			t.Errorf("iso: %v", f)
		}
	}, func(f *Fault) {
		// done re-enters: another Go and a CallIsolated, with no lock held.
		g := CallIsolated(context.Background(), "again", func() { fire(fkPanicErr) }, nil)
		if g == nil || g.Kind != Panic {
			t.Errorf("again: %v", g)
		}
		if f != nil {
			t.Errorf("outer: %v", f)
		}
		out <- "ok"
	})
	<-out

	// Worker: fn calls Do on its own worker (nested, no deadlock), Close, and
	// report calls Do again.
	var w *Worker
	var reports []*Fault
	w = NewWorker("w", func(f *Fault) {
		reports = append(reports, f)
		if len(reports) == 1 {
			ran := false
			if w.Do(func() { ran = true }) != nil || !ran {
				t.Error("Do inside report did not run")
			}
		}
	})
	order := []int{}
	f := w.Do(func() {
		order = append(order, 1)
		if nf := w.Do(func() { order = append(order, 2); fire(fkPanicErr) }); nf == nil || nf.Kind != Panic {
			t.Errorf("nested: %v", nf)
		}
		order = append(order, 3)
		w.Close()
		w.Close()
		order = append(order, 4)
		fire(fkGoexit)
	})
	if f == nil || f.Kind != Goexit {
		t.Fatalf("outer: %v", f)
	}
	if len(order) != 4 || order[0] != 1 || order[1] != 2 || order[2] != 3 || order[3] != 4 {
		t.Fatalf("order %v", order)
	}
	if len(reports) != 2 {
		t.Fatalf("reports %v", reports)
	}
	// closed: fn does not run; the answer is a stopped fault, for all three forms
	ran := false
	for _, f := range []*Fault{
		w.Do(func() { ran = true }),
		w.DoCtx(context.Background(), func() { ran = true }),
		w.DoUntil(noCtx, make(chan struct{}), func() { ran = true }),
	} {
		if f == nil || f.Kind != Canceled || !errors.Is(f, ErrStopped) {
			t.Fatalf("after Close: %v", f)
		}
	}
	if ran || len(reports) != 2 {
		t.Fatalf("fn ran on a closed Worker (%v) or a fault was reported (%d)", ran, len(reports))
	}
	// cleanup caller code after Close uses CallIsolated explicitly
	if f := CallIsolated(context.Background(), "cleanup", func() { fire(fkPanicString) }, nil); f == nil || f.Text != "a string" {
		t.Fatalf("cleanup: %v", f)
	}
	snap.Settled(t)
}

// TestGuardC7SequentialIsolatedOrder: CallIsolated has ended fn when it
// returns (the mutation "return before the helper started" breaks this), so
// consecutive calls and the caller's later code are in program order.
func TestGuardC7SequentialIsolatedOrder(t *testing.T) {
	var log []int
	for i := 0; i < 200; i++ {
		i := i
		ran := false
		if f := CallIsolated(context.Background(), "x", func() { ran = true; log = append(log, i) }, nil); f != nil {
			t.Fatal(f)
		}
		if !ran {
			t.Fatalf("call %d returned before fn ran", i)
		}
		log = append(log, -i-1)
	}
	for i := 0; i < 200; i++ {
		if log[2*i] != i || log[2*i+1] != -i-1 {
			t.Fatalf("order broken at %d: %v", i, log[2*i:2*i+2])
		}
	}
}

// TestGuardIsolatedContext: ctx done before: fn does not run; ctx ends while fn
// runs: Canceled at once, fn finishes later with its late fault dropped and
// nothing leaks; ctx done when the result arrives: Canceled.
func TestGuardIsolatedContext(t *testing.T) {
	snap := gosnap.Take()
	pre, cancel := context.WithCancelCause(context.Background())
	cancel(errBoom)
	ran := false
	f := CallIsolated(pre, "x", func() { ran = true }, nil)
	if ran || f == nil || f.Kind != Canceled || !errors.Is(f, errBoom) {
		t.Fatalf("pre-cancelled: ran=%v f=%v", ran, f)
	}
	for _, late := range []fk{fkNone, fkPanicErr, fkGoexit} {
		ctx, cancel := context.WithCancel(context.Background())
		started, gate, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() { <-started; cancel() }()
		var lates []*Fault
		lateCh := make(chan struct{}, 1)
		f := CallIsolated(ctx, "x", func() {
			defer close(finished)
			close(started)
			<-gate
			fire(late)
		}, func(f *Fault) { lates = append(lates, f); lateCh <- struct{}{}; fire(fkPanicErr) })
		if f == nil || f.Kind != Canceled || !errors.Is(f, context.Canceled) {
			t.Fatalf("late=%v: %v", late, f)
		}
		close(gate)
		<-finished
		if late != fkNone {
			<-lateCh // called once on the helper, a fault of late itself swallowed
			if msg := matches(lates[0], late, "x"); msg != "" {
				t.Fatalf("late=%v: %s", late, msg)
			}
		}
		if len(lateCh) != 0 {
			t.Fatal("late called twice")
		}
	}
	for i := 0; i < 300; i++ { // the result and ctx.Done are both ready: the answer is Canceled
		ctx, cancel2 := context.WithCancel(context.Background())
		cancel2()
		c := &isoCall{res: make(chan *Fault, 1)}
		c.state.Store(isoDelivered)
		c.res <- nil
		if f := await(ctx, "x", nil, c, ctx.Done()); f == nil || f.Kind != Canceled {
			t.Fatalf("done on arrival: %v", f)
		}
	}
	snap.Settled(t)
}

// TestGuardWorkerOrderAndReplacement: concurrent submitters, faults of every
// kind in the middle: per-submitter order, no overlap, nothing lost or
// duplicated, one goroutine at a time.
func TestGuardWorkerOrderAndReplacement(t *testing.T) {
	snap := gosnap.Take()
	var reports atomic.Int32
	w := NewWorker("w", func(*Fault) { reports.Add(1) })
	const subs, per = 8, 60
	var in, overlap atomic.Int32
	logs := make([][]int, subs)
	var wg sync.WaitGroup
	wantReports := int32(0)
	kinds := [...]fk{fkNone, fkPanicErr, fkGoexit, fkNone, fkPanicNil, fkGoexit}
	for s := 0; s < subs; s++ {
		for i := 0; i < per; i++ {
			if kinds[(s+i)%len(kinds)] != fkNone {
				wantReports++
			}
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < per; i++ {
				k := kinds[(s+i)%len(kinds)]
				f := w.Do(func() {
					if in.Add(1) != 1 {
						overlap.Add(1)
					}
					logs[s] = append(logs[s], i)
					in.Add(-1)
					fire(k)
				})
				if msg := matches(f, k, "w"); msg != "" {
					t.Error(msg)
				}
			}
		}()
	}
	wg.Wait()
	w.Close()
	if overlap.Load() != 0 {
		t.Fatal("two calls overlapped")
	}
	for s, l := range logs {
		if len(l) != per {
			t.Fatalf("submitter %d: %d calls ran, want %d", s, len(l), per)
		}
		for i, v := range l {
			if v != i {
				t.Fatalf("submitter %d: order %v", s, l)
			}
		}
	}
	if reports.Load() != wantReports {
		t.Fatalf("reports %d want %d", reports.Load(), wantReports)
	}
	snap.Settled(t)
}

// TestGuardWorkerCollected: a Worker that was used and dropped without Close
// does not keep its goroutine for ever.
func TestGuardWorkerCollected(t *testing.T) {
	snap := gosnap.Take()
	func() {
		w := NewWorker("w", nil)
		_ = w.Do(func() {})
		_ = w.Do(func() { runtime.Goexit() })
	}()
	for i := 0; i < 5; i++ {
		runtime.GC()
	}
	snap.Settled(t)
}

// TestGuardWorkerIdleStartsNothing: NewWorker starts no goroutine.
func TestGuardWorkerIdleStartsNothing(t *testing.T) {
	snap := gosnap.Take()
	w := NewWorker("w", nil)
	if len(snap.Started()) != 0 {
		t.Fatalf("goroutines started: %v", snap.Started())
	}
	w.Close()
	if f := w.Do(func() { t.Error("ran") }); f == nil || !errors.Is(f, ErrStopped) {
		t.Fatalf("after Close: %v", f)
	}
	snap.Settled(t)
}

// TestGuardWorkerDoCtx: DoCtx gives up on ctx at every stage (before, while
// waiting for the turn, while fn runs); an abandoned fn finishes on the
// worker, its late fault is reported, and the worker is free again only then.
func TestGuardWorkerDoCtx(t *testing.T) {
	snap := gosnap.Take()
	var mu sync.Mutex
	var reports []*Fault
	w := NewWorker("w", func(f *Fault) { mu.Lock(); reports = append(reports, f); mu.Unlock() })

	// 1: while fn runs. fn blocks on gate1; the ctx ends; DoCtx returns at once.
	ctx1, cancel1 := context.WithCancel(context.Background())
	started1, gate1, ended1 := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() { <-started1; cancel1() }()
	f := w.DoCtx(ctx1, func() { defer close(ended1); close(started1); <-gate1; fire(fkGoexit) })
	if f == nil || f.Kind != Canceled || f.What != "w" {
		t.Fatalf("while fn runs: %v", f)
	}

	// 2: the worker is busy with the abandoned call: a second DoCtx waits for
	// its turn and gives up on its own ctx, without running fn.
	ctx2, cancel2 := context.WithCancel(context.Background())
	waiting := make(chan struct{})
	res2 := make(chan *Fault, 1)
	ran2 := false
	go func() {
		close(waiting)
		res2 <- w.DoCtx(ctx2, func() { ran2 = true })
	}()
	<-waiting
	cancel2()
	if f := <-res2; f == nil || f.Kind != Canceled {
		t.Fatalf("while waiting for the turn: %v", f)
	}
	if ran2 {
		t.Fatal("fn ran although its ctx ended while it waited for the turn")
	}

	// 3: a plain Do queues behind the abandoned call and runs after it ended;
	// the late Goexit was reported once and the worker was replaced.
	res3 := make(chan *Fault, 1)
	go func() { res3 <- w.Do(func() {}) }()
	close(gate1)
	<-ended1
	if f := <-res3; f != nil {
		t.Fatalf("Do behind the abandoned call: %v", f)
	}
	mu.Lock()
	n, k := len(reports), Kind(0)
	if n > 0 {
		k = reports[0].Kind
	}
	mu.Unlock()
	if n != 1 || k != Goexit {
		t.Fatalf("late fault reports: %d (kind %v), want one Goexit", n, k)
	}

	// 4: done on entry.
	ctx4, cancel4 := context.WithCancel(context.Background())
	cancel4()
	if f := w.DoCtx(ctx4, func() { t.Error("ran") }); f == nil || f.Kind != Canceled {
		t.Fatalf("done ctx: %v", f)
	}
	// 5: nil ctx is Do; a nested DoCtx never gives up on itself.
	if f := w.DoCtx(noCtx, func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		ran := false
		if f := w.DoCtx(ctx, func() { ran = true }); f == nil || ran { // done ctx on entry still cancels
			t.Errorf("nested with a done ctx: %v ran=%v", f, ran)
		}
		live, cancel5 := context.WithCancel(context.Background())
		defer cancel5()
		if f := w.DoCtx(live, func() { ran = true }); f != nil || !ran {
			t.Errorf("nested: %v ran=%v", f, ran)
		}
	}); f != nil {
		t.Fatal(f)
	}
	w.Close()
	snap.Settled(t)
}

// TestGuardWorkerDoUntil: the stop channel gives up like a ctx, with ErrStopped.
func TestGuardWorkerDoUntil(t *testing.T) {
	snap := gosnap.Take()
	var mu sync.Mutex
	late := 0
	w := NewWorker("w", func(*Fault) { mu.Lock(); late++; mu.Unlock() })
	closed := make(chan struct{})
	close(closed)
	if f := w.DoUntil(noCtx, closed, func() { t.Error("ran") }); f == nil || f.Kind != Canceled || !errors.Is(f, ErrStopped) {
		t.Fatalf("closed stop: %v", f)
	}
	stop := make(chan struct{})
	started, gate, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() { <-started; close(stop) }()
	f := w.DoUntil(context.Background(), stop, func() { defer close(ended); close(started); <-gate; fire(fkPanicErr) })
	if f == nil || f.Kind != Canceled || !errors.Is(f, ErrStopped) || errors.Is(f, context.Canceled) {
		t.Fatalf("stop while running: %v", f)
	}
	// waiting for the turn behind the abandoned call: its own stop ends the wait
	stop2 := make(chan struct{})
	res := make(chan *Fault, 1)
	go func() { res <- w.DoUntil(noCtx, stop2, func() { t.Error("ran behind the abandoned call") }) }()
	close(stop2)
	if f := <-res; f == nil || !errors.Is(f, ErrStopped) {
		t.Fatalf("stop while waiting: %v", f)
	}
	// a done ctx names itself, not ErrStopped
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if f := w.DoUntil(ctx, make(chan struct{}), func() {}); f == nil || !errors.Is(f, context.Canceled) || errors.Is(f, ErrStopped) {
		t.Fatalf("done ctx: %v", f)
	}
	close(gate)
	<-ended
	if f := w.Do(func() {}); f != nil { // behind the abandoned call
		t.Fatal(f)
	}
	mu.Lock()
	if late != 1 {
		t.Fatalf("late fault reported %d times", late)
	}
	mu.Unlock()
	w.Close()
	snap.Settled(t)
}

// TestGuardIsolatedLate: late is called once, on the helper, only when fn ends in
// a fault after the call returned Canceled (or the context ended in the instant
// the fault arrived); never for a normal return, never for a call that returned
// fn's own result.
func TestGuardIsolatedLate(t *testing.T) {
	snap := gosnap.Take()
	for _, k := range []fk{fkNone, fkPanicErr, fkGoexit} {
		// ctx never ends: the result is fn's; late must not be called
		var calls atomic.Int32
		f := CallIsolated(context.Background(), "x", func() { fire(k) }, func(*Fault) { calls.Add(1) })
		if msg := matches(f, k, "x"); msg != "" {
			t.Fatal(msg)
		}
		if calls.Load() != 0 {
			t.Fatalf("%v: late called for a result that was returned", k)
		}
		// pre-cancelled: fn does not run, late not called
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if f := CallIsolated(ctx, "x", func() { t.Error("ran") }, func(*Fault) { calls.Add(1) }); f == nil || f.Kind != Canceled || calls.Load() != 0 {
			t.Fatalf("pre-cancelled: %v late=%d", f, calls.Load())
		}
		// a done ctx at the instant a faulting result arrives: late gets the fault
		c := &isoCall{res: make(chan *Fault, 1)}
		c.state.Store(isoDelivered)
		got := make(chan *Fault, 1)
		var fault *Fault
		if k != fkNone {
			fault = &Fault{What: "x", Kind: Panic, Text: "t"}
			if k == fkGoexit {
				fault.Kind = Goexit
			}
		}
		c.res <- fault
		if f := await(ctx, "x", func(f *Fault) { got <- f }, c, ctx.Done()); f == nil || f.Kind != Canceled {
			t.Fatalf("arrival: %v", f)
		}
		if k != fkNone {
			if g := <-got; g == nil || g.Kind != fault.Kind {
				t.Fatalf("arrival late: %v", g)
			}
		}
	}
	snap.Settled(t)
}

// TestGuardGoid pins the one runtime format the package reads: the header of a
// goroutine's own stack trace. If it ever changes the id reads 0 ("not nested":
// a nested Do queues, which hangs TestGuardC6Reentry) and this test says why.
func TestGuardGoid(t *testing.T) {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	if !regexp.MustCompile(`^goroutine \d+ \[running\]:`).Match(buf) {
		t.Fatalf("the runtime's stack header changed: %q", buf)
	}
	mine := goid()
	if mine <= 0 {
		t.Fatalf("goid() = %d", mine)
	}
	if goid() != mine {
		t.Fatal("goid is not stable on one goroutine")
	}
	other := make(chan int64)
	go func() { other <- goid() }()
	if o := <-other; o <= 0 || o == mine {
		t.Fatalf("goid() on another goroutine = %d (mine %d)", o, mine)
	}
}

// hotDispatcher is the recommended hot-path pattern: an SDK goroutine that hands
// many parts to caller code, started by Go, calling Call per part (3 ns, no
// allocation). A panic comes back from Call; a Goexit ends the goroutine, and
// done (which receives it) counts the part as delivered, records the fault and
// starts the next goroutine with the parts that remain.
type hotDispatcher struct {
	kinds     []fk
	next      int   // the next part to hand out (used by one goroutine at a time)
	delivered []int // parts in the order caller code saw them
	faults    []*Fault
	starts    int
	fin       chan struct{}
}

func (d *hotDispatcher) start() {
	d.starts++
	Go("dispatcher", d.loop, d.done)
}

func (d *hotDispatcher) loop() {
	for d.next < len(d.kinds) {
		i := d.next
		d.next++ // counted before the call: a Goexit must not repeat the part
		if f := Call("emit", func() { d.delivered = append(d.delivered, i); fire(d.kinds[i]) }); f != nil {
			d.faults = append(d.faults, f)
		}
	}
}

func (d *hotDispatcher) done(f *Fault) {
	if f != nil { // the Goexit of an emit ended the loop
		d.faults = append(d.faults, f)
	}
	if d.next < len(d.kinds) {
		d.start()
		return
	}
	close(d.fin)
}

// TestGuardHotPathDispatcher: Go + Call per part + restart in done: order kept,
// nothing lost or duplicated, one fault per faulty part, one new goroutine per
// Goexit.
func TestGuardHotPathDispatcher(t *testing.T) {
	snap := gosnap.Take()
	for seed := uint64(1); seed <= 200; seed++ {
		r := rand.New(rand.NewPCG(seed, 7))
		n := 1 + r.IntN(300)
		d := &hotDispatcher{kinds: make([]fk, n), fin: make(chan struct{})}
		wantFaults, wantGoexits := 0, 0
		for i := range d.kinds {
			if r.IntN(4) == 0 {
				d.kinds[i] = fk(1 + r.IntN(int(fkCount)-1))
				wantFaults++
				if d.kinds[i].goexits() {
					wantGoexits++
				}
			}
		}
		restarts := wantGoexits // a Goexit on the last part leaves nothing to restart
		if d.kinds[n-1].goexits() {
			restarts--
		}
		d.start()
		<-d.fin
		if len(d.delivered) != n {
			t.Fatalf("seed %d: %d parts delivered, want %d", seed, len(d.delivered), n)
		}
		for i, v := range d.delivered {
			if v != i {
				t.Fatalf("seed %d: order broken at %d: %d", seed, i, v)
			}
		}
		if len(d.faults) != wantFaults {
			t.Fatalf("seed %d: %d faults reported, want %d", seed, len(d.faults), wantFaults)
		}
		if d.starts != 1+restarts {
			t.Fatalf("seed %d: %d goroutines, want %d", seed, d.starts, 1+restarts)
		}
	}
	snap.Settled(t)
}
