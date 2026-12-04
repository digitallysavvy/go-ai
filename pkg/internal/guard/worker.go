package guard

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
)

// Worker is a long-lived ordered runner for hot paths that need Goexit
// survival without a goroutine per call.
//
//   - Do runs fn on the worker's goroutine and waits for it. Calls run one at a
//     time in submission order (concurrent callers queue on the hand-off in the
//     order they arrive; one caller's calls are in program order).
//   - DoCtx is Do that stops waiting when ctx ends (see DoCtx): the per-chunk
//     form of "read the next item, but give up when the deadline passes".
//   - A panic or Goexit of fn is reported once to the report function given to
//     NewWorker (nil: dropped) and returned by Do. After a Goexit the worker's
//     goroutine ends and is replaced before Do returns: nothing is lost or
//     duplicated, the next Do runs on the replacement, order is kept.
//   - A fault of report is swallowed and never keeps Do from returning.
//   - At most one goroutine per Worker, started by the first Do (a Worker that is
//     never used starts none); no queue: Do is a synchronous hand-off. A dropped
//     Worker that was not Closed ends its goroutine when it is collected.
//   - The guard holds no lock while fn or report runs. fn may call Close, and
//     may call Do on its own Worker: that call runs at once on the worker's
//     goroutine, inside the current one (nesting, not queueing: a call that
//     queued behind its own caller would wait for itself). Both are found by the
//     goroutine's identity, looked up only when Do finds the worker busy, never
//     on the uncontended path. A fault of such a nested call is reported and
//     returned as for any call; a Goexit in it unwinds the enclosing call too,
//     and both are reported (each run ended without returning).
//   - Close ends the goroutine once the call in flight has ended; it never
//     waits. A Do after Close still runs fn (cleanup must run), on a goroutine of
//     its own for that call, in order, with the same reporting.
type Worker struct{ c *core }

type core struct {
	what   string
	report func(*Fault)

	turn chan struct{} // cap 1: held by the Do that owns the worker
	req  chan func()
	res  chan *Fault // cap 1: the fault (or nil) of the call that owns turn
	quit chan struct{}

	state   atomic.Int32 // the call that owns turn: callRunning, callDelivered, callAbandoned
	once    sync.Once
	gid     atomic.Int64 // goroutine running the current call (0: none yet)
	started bool         // the loop goroutine was started (guarded by turn)
}

// NewWorker returns an idle Worker. what names the caller code it runs (used for
// the fault's What); report may be nil.
func NewWorker(what string, report func(*Fault)) *Worker {
	c := &core{
		what:   what,
		report: report,
		turn:   make(chan struct{}, 1),
		req:    make(chan func()),
		res:    make(chan *Fault, 1),
		quit:   make(chan struct{}),
	}
	w := &Worker{c: c}
	runtime.AddCleanup(w, (*core).shutdown, c)
	return w
}

const (
	callRunning   int32 = iota // fn was handed off (or is running); its result is awaited
	callDelivered              // the worker is delivering the result to the waiting Do
	callAbandoned              // the waiting DoCtx gave up: the worker releases the worker itself
)

// Do runs fn on the worker's goroutine and waits. It returns the fault of fn
// (also reported), or nil. It allocates nothing.
func (w *Worker) Do(fn func()) *Fault { return w.c.do(nil, fn) }

// DoCtx is Do that stops waiting when ctx ends, with the rules of CallIsolated:
// ctx done on entry: fn does not run, the result is a Canceled fault; ctx ends
// while the call waits its turn or the hand-off: fn does not run, Canceled; ctx
// ends while fn runs: Canceled at once, fn is left to finish on the worker
// (the worker is busy until it has: later calls wait behind it, each for as
// long as its own ctx allows), and its late fault, if any, IS reported to the
// worker's report function (nothing else can receive it); ctx done when fn's
// result arrives: Canceled. A nested call (fn calling DoCtx on its own Worker)
// cannot give up on itself: it runs at once and ctx is not consulted. ctx nil is
// Do. It allocates nothing.
func (w *Worker) DoCtx(ctx context.Context, fn func()) *Fault { return w.c.do(ctx, fn) }

func (c *core) do(ctx context.Context, fn func()) *Fault {
	var stop <-chan struct{}
	if ctx != nil {
		if ctx.Err() != nil {
			return canceled(c.what, ctx)
		}
		stop = ctx.Done()
	}
	select {
	case c.turn <- struct{}{}:
	default:
		if g := c.gid.Load(); g != 0 && g == goid() {
			return c.inline(fn)
		}
		select {
		case c.turn <- struct{}{}:
		case <-stop:
			return canceled(c.what, ctx)
		}
	}
	c.state.Store(callRunning)
	if !c.handOff(fn, stop) {
		<-c.turn
		return canceled(c.what, ctx)
	}
	select {
	case f := <-c.res:
		<-c.turn
		if ctx != nil && ctx.Err() != nil {
			return canceled(c.what, ctx)
		}
		return f
	case <-stop:
		if c.state.CompareAndSwap(callRunning, callAbandoned) {
			return canceled(c.what, ctx) // the worker releases the turn when fn ends
		}
		<-c.res // the worker was already delivering
		<-c.turn
		return canceled(c.what, ctx)
	}
}

// Close ends the worker's goroutine once the call in flight has ended. It never
// waits and is safe to call from inside fn, from report, and more than once.
func (w *Worker) Close() { w.c.shutdown() }

func (c *core) shutdown() { c.once.Do(func() { close(c.quit) }) }

func (c *core) closed() bool {
	select {
	case <-c.quit:
		return true
	default:
		return false
	}
}

// handOff gives fn to the worker (a goroutine of its own once the worker is
// closed). It returns false when stop ended first: fn was not handed off.
func (c *core) handOff(fn func(), stop <-chan struct{}) bool {
	if c.closed() {
		c.oneShot(fn)
		return true
	}
	if !c.started {
		c.started = true
		go c.loop()
	}
	select {
	case c.req <- fn:
	case <-c.quit:
		c.oneShot(fn)
	case <-stop:
		return false
	}
	return true
}

// oneShot runs fn on a goroutine of its own (the worker is closed).
func (c *core) oneShot(fn func()) {
	go func() {
		c.gid.Store(goid())
		c.runOne(fn, false)
	}()
}

// finish hands the result of the call to the Do that waits for it; when that
// DoCtx gave up, the worker releases the turn the call held.
func (c *core) finish(f *Fault) {
	if c.state.CompareAndSwap(callRunning, callDelivered) {
		c.res <- f
		return
	}
	<-c.turn
}

func (c *core) loop() {
	c.gid.Store(goid())
	for {
		select {
		case fn := <-c.req:
			c.runOne(fn, true)
		case <-c.quit:
			return
		}
	}
}

// runOne runs one call, reports its fault and hands the fault (nil for a normal
// return) to the Do that owns turn. When it runs on the loop goroutine and that
// goroutine is ending (a Goexit), it starts the replacement first.
func (c *core) runOne(fn func(), loop bool) {
	returned := false
	defer func() {
		if returned {
			c.finish(nil)
			return
		}
		rec := recover()
		ending := true // the goroutine ends unless a panic was recovered and report returned
		var f *Fault
		defer func() { // last: runs even when report ends the goroutine
			if loop && ending && !c.closed() {
				go c.loop()
			}
			c.finish(f)
		}()
		f = newFault(c.what, rec)
		c.callReport(f)
		ending = rec == nil
	}()
	fn()
	returned = true
}

func (c *core) callReport(f *Fault) {
	if c.report == nil {
		return
	}
	defer func() { _ = recover() }()
	c.report(f)
}

// inline runs a nested call on the worker's own goroutine.
func (c *core) inline(fn func()) (fault *Fault) {
	returned := false
	defer func() {
		if returned {
			return
		}
		fault = newFault(c.what, recover())
		c.callReport(fault)
	}()
	fn()
	returned = true
	return nil
}

// goid returns the id of the calling goroutine (the number in the first line of
// a stack trace). Used only to recognise a re-entrant Worker.Do.
func goid() int64 {
	var buf [40]byte
	b := buf[:runtime.Stack(buf[:], false)]
	const prefix = "goroutine "
	if len(b) < len(prefix) {
		return -1
	}
	var n int64
	for _, ch := range b[len(prefix):] {
		if ch < '0' || ch > '9' {
			break
		}
		n = n*10 + int64(ch-'0')
	}
	return n
}
