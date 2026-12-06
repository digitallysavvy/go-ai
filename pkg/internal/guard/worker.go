package guard

import (
	"context"
	"errors"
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
//     goroutine ends and is replaced (by the time the next Do hands its call off): nothing is lost or
//     duplicated, the next Do runs on the replacement, order is kept. The same
//     holds when the goroutine ends for another reason (a Goexit that a deferred
//     panic of fn interrupted): the goroutine's own exit starts the replacement.
//   - A fault of report is swallowed and never keeps Do from returning.
//   - At most one goroutine per Worker, started by the first Do (a Worker that is
//     never used starts none); no queue: Do is a synchronous hand-off. A dropped
//     Worker that was not Closed ends its goroutine when it is collected.
//   - The guard holds no lock while fn or report runs. fn may call Close, and
//     may call Do on its own Worker: that call runs at once on the worker's
//     goroutine, inside the current one (nesting, not queueing: a call that
//     queued behind its own caller would wait for itself). Both are found by the
//     goroutine's identity (goid, the one unexported function that reads the
//     runtime's stack header, pinned by TestGuardGoid), looked up only when Do
//     finds the worker busy, never on the idle path. If the identity cannot be
//     read the call is treated as NOT nested: it queues (never runs on the wrong
//     goroutine). A fault of such a nested call is reported and
//     returned as for any call; a Goexit in it unwinds the enclosing call too,
//     and both are reported (each run ended without returning). Only the
//     worker's own goroutine nests: a Do from another goroutine that fn started
//     and then waits for queues behind fn, and a plain Do there can never
//     return (fn waits for it, it waits for fn); such a goroutine must use
//     DoCtx or DoUntil, or fn must not wait for it. The same holds for two
//     Workers whose calls wait for each other.
//   - Close returns promptly and never waits for caller code. From the moment
//     it begins, every Do, DoCtx and DoUntil whose fn has not started running
//     returns a Canceled fault with ErrStopped without running fn: calls
//     queued behind the call in flight and calls made later alike (a later Do
//     returns at once; it does not wait for the call in flight). The call in
//     flight keeps running to its end on the worker's goroutine; its own caller
//     still gets its real result or fault, and a fault is still reported once.
//     Close is idempotent and safe from inside fn and report. A call nested in
//     fn (see above) still runs. A site that must run caller code after the
//     Worker is closed (cleanup) uses CallIsolated there, explicitly.
//   - CloseWait is Close followed by a wait until no call is running (the call
//     in flight has ended and been reported) or until ctx ends: for owners that
//     must know no caller code runs before they free something. From inside the
//     worker's own call it returns nil at once (you are the in-flight call).
type Worker struct {
	_ noCopy // go vet (copylocks) rejects a copy: a copy shares the core, which the original's collection would close
	c *core
}

// noCopy makes go vet report a copy of the struct that holds it.
type noCopy struct{}

// Lock and Unlock are the methods copylocks looks for; they do nothing.
func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}

// core returns the worker's state, or panics with the fix for a nil or zero
// Worker (one not made by NewWorker).
func (w *Worker) core() *core {
	if w == nil || w.c == nil {
		panic("guard: Worker used without NewWorker (nil or zero Worker)")
	}
	return w.c
}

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
func (w *Worker) Do(fn func()) *Fault {
	f := w.core().do(noCtx, nil, fn)
	runtime.KeepAlive(w) // the cleanup of a collected Worker closes it: not under a running call
	return f
}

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
func (w *Worker) DoCtx(ctx context.Context, fn func()) *Fault {
	f := w.core().do(ctx, nil, fn)
	runtime.KeepAlive(w)
	return f
}

// ErrStopped is the cause of a Canceled fault that DoUntil returns because its
// stop channel was closed (a ctx that ended reports its own cause).
var ErrStopped = errors.New("guard: stopped")

// DoUntil is DoCtx with a second way to stop waiting: the channel stop (a
// step's interrupt). Either ending gives up as DoCtx does; when it is stop that
// ended the wait the fault's Err is ErrStopped. ctx may be nil, stop may be nil.
func (w *Worker) DoUntil(ctx context.Context, stop <-chan struct{}, fn func()) *Fault {
	f := w.core().do(ctx, stop, fn)
	runtime.KeepAlive(w)
	return f
}

// cancelFault is the Canceled fault for whatever ended the wait: a done ctx
// (its cause) or else the stop channel.
func (c *core) cancelFault(ctx context.Context) *Fault {
	if ctx != nil && ctx.Err() != nil {
		return canceled(c.what, ctx)
	}
	return &Fault{What: c.what, Kind: Canceled, Err: ErrStopped}
}

func ended(ctx context.Context, stop <-chan struct{}) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func (c *core) do(ctx context.Context, stop <-chan struct{}, fn func()) *Fault {
	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	if ended(ctx, stop) {
		return c.cancelFault(ctx)
	}
	select {
	case c.turn <- struct{}{}:
	default:
		if g := c.gid.Load(); g != 0 && g == goid() {
			return c.inline(fn)
		}
		if c.closed() { // a closed Worker does not wait for the call in flight
			return c.cancelFault(ctx)
		}
		select {
		case c.turn <- struct{}{}:
		case <-c.quit: // Close releases the calls queued behind a call that may never end
			return c.cancelFault(ctx)
		case <-ctxDone:
			return c.cancelFault(ctx)
		case <-stop:
			return c.cancelFault(ctx)
		}
	}
	if c.closed() {
		<-c.turn
		return c.cancelFault(ctx)
	}
	c.state.Store(callRunning)
	if !c.handOff(fn, ctxDone, stop) {
		<-c.turn
		return c.cancelFault(ctx)
	}
	select {
	case f := <-c.res:
		<-c.turn
		if ended(ctx, stop) {
			return c.cancelFault(ctx)
		}
		return f
	case <-ctxDone:
		return c.abandon(ctx)
	case <-stop:
		return c.abandon(ctx)
	}
}

// abandon gives up on the call in flight: the worker releases the turn when fn
// ends, unless it is already delivering the result.
func (c *core) abandon(ctx context.Context) *Fault {
	if !c.state.CompareAndSwap(callRunning, callAbandoned) {
		<-c.res
		<-c.turn
	}
	return c.cancelFault(ctx)
}

// Close ends the worker's goroutine once the call in flight has ended. It never
// waits and is safe to call from inside fn, from report, more than once, and on
// a nil or zero Worker (a no-op).
func (w *Worker) Close() {
	if w == nil || w.c == nil {
		return // a deferred Close of a Worker that was never made
	}
	w.c.shutdown()
}

// CloseWait does Close and then waits until no call is running (the call in
// flight has ended and its fault, if any, was reported), or until ctx ends
// (then it returns context.Cause(ctx); ctx may be nil: wait for ever). Called
// from inside the worker's own call (fn or report) it returns nil at once: you
// are the in-flight call, waiting for it would wait for yourself. For owners
// that must know no caller code runs before they free something. A goroutine
// that fn started and waits for must not CloseWait (it would wait for fn).
func (w *Worker) CloseWait(ctx context.Context) error {
	if w == nil || w.c == nil {
		return nil
	}
	c := w.c
	c.shutdown()
	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	select {
	case c.turn <- struct{}{}:
	default:
		if g := c.gid.Load(); g != 0 && g == goid() {
			return nil
		}
		select {
		case c.turn <- struct{}{}:
		case <-ctxDone:
			return context.Cause(ctx)
		}
	}
	<-c.turn
	runtime.KeepAlive(w)
	return nil
}

func (c *core) shutdown() { c.once.Do(func() { close(c.quit) }) }

func (c *core) closed() bool {
	select {
	case <-c.quit:
		return true
	default:
		return false
	}
}

// handOff gives fn to the worker. It returns false when stop or ctx ended first,
// or the worker was closed: fn was not handed off.
func (c *core) handOff(fn func(), ctxDone, stop <-chan struct{}) bool {
	if !c.started {
		c.started = true
		go c.loop()
	}
	select {
	case c.req <- fn:
		return true
	case <-c.quit:
		return false
	case <-ctxDone:
		return false
	case <-stop:
		return false
	}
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

// loop is the worker's goroutine. It ends only by Close (then it returns) or by
// a Goexit that unwinds a call (a Goexit of fn, or of a deferred call of fn that
// ran while fn panicked, or a Goexit of report). The deferred function below is
// the ONLY place that starts a replacement, and it does so exactly when this
// goroutine did not return: one loop goroutine at a time, never none while the
// Worker is open, whatever Kind the fault of that call was given.
func (c *core) loop() {
	c.gid.Store(goid())
	returned := false
	defer func() {
		if !returned && !c.closed() {
			go c.loop()
		}
	}()
	for {
		select {
		case fn := <-c.req:
			if c.closed() { // Close began before the call started: it does not run
				c.finish(c.cancelFault(noCtx))
				returned = true
				return
			}
			c.runOne(fn)
		case <-c.quit:
			returned = true
			return
		}
	}
}

// runOne runs one call, reports its fault and hands the fault (nil for a normal
// return) to the Do that owns turn. A panic is recovered and the loop goes on; a
// Goexit unwinds through here and ends the loop goroutine, whose own defer starts
// the replacement (runOne does not decide that).
func (c *core) runOne(fn func()) {
	returned := false
	defer func() {
		if returned {
			c.finish(nil)
			return
		}
		rec := recover()
		var f *Fault
		defer func() { c.finish(f) }() // last: runs even when report ends the goroutine
		f = newFault(c.what, rec)
		c.callReport(f)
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

var goidBufs = sync.Pool{New: func() any { return new([40]byte) }}

// goid returns the id of the calling goroutine, read from the header of its own
// stack trace ("goroutine 123 [running]:"), or 0 when the header is not in that
// form. It is the only place that depends on that format; TestGuardGoid pins it.
// Used only to recognise a re-entrant Worker.Do (0 is never equal to a worker's
// id, so an unreadable header means "not nested": the call queues).
func goid() int64 {
	bp := goidBufs.Get().(*[40]byte) // runtime.Stack makes its argument escape: pool it
	defer goidBufs.Put(bp)
	return parseGoid(bp[:runtime.Stack(bp[:], false)])
}

// parseGoid reads the id from a stack header. 0: not in the form, cut inside
// the digits (the id may be longer), or larger than an int64.
func parseGoid(b []byte) int64 {
	const prefix = "goroutine "
	if len(b) <= len(prefix) || string(b[:len(prefix)]) != prefix {
		return 0
	}
	var n int64
	digits := 0
	for _, ch := range b[len(prefix):] {
		if ch < '0' || ch > '9' {
			break
		}
		d := int64(ch - '0')
		if n > (1<<63-1-d)/10 {
			return 0 // overflow
		}
		n = n*10 + d
		digits++
	}
	if digits == 0 || digits == len(b)-len(prefix) {
		return 0
	}
	return n
}
