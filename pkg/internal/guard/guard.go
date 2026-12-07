package guard

import (
	"bytes"
	"context"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// noCtx is the nil context (a nil ctx means "none" to Call, CallIsolated and the
// Worker methods).
var noCtx context.Context

// Kind says how guarded code failed.
type Kind uint8

const (
	// Panic: the code panicked (with any value, nil included).
	Panic Kind = iota + 1
	// Goexit: the code ended its goroutine with runtime.Goexit.
	Goexit
	// Canceled: CallIsolated stopped waiting because ctx was done; Err is the
	// cause. The code may still be running or may have run (see CallIsolated).
	Canceled
	// Abandoned: Inspect stopped waiting because ctx was done; Err is the
	// cause. What the read of the caller's error produced, if anything, is
	// discarded inside the package.
	Abandoned
)

func (k Kind) String() string {
	switch k {
	case Panic:
		return "panic"
	case Goexit:
		return "goexit"
	case Canceled:
		return "canceled"
	case Abandoned:
		return "abandoned"
	}
	return "unknown"
}

// Fault is what a guarded call reports. What is the site's name for the caller
// code ("audio source", "Conn.Close"). For Kind Panic, Text is the panic value
// printed by cycleguard.PanicText (safe against a value whose own text method
// panics or calls Goexit; never a stack; at most MaxErrorText bytes, cut at a
// character boundary with a "[Output truncated: N characters omitted.]" marker
// inside that bound, so Error() of a Panic fault is bounded too). For Kind Goexit, Text is empty. For
// Kind Canceled, Err is the context's cause and Unwrap returns it.
//
// For Kind Panic, Value is the value the code passed to panic (for panic(nil)
// the *runtime.PanicNilError); nil for Goexit and Canceled. Value is the
// caller's own object: compare it by identity with ValueIs (a site that must
// re-panic http.ErrAbortHandler asks f.ValueIs(http.ErrAbortHandler)) and never
// call its methods outside a guard (its Error or String may panic or Goexit:
// Text is the safe printing of it). Value stays reachable on purpose, so that a
// site can errors.As it or compare it: the TEXT of a panic is bounded, the VALUE
// is the caller's object and is not copied, cut or limited by the SDK.
type Fault struct {
	What  string
	Kind  Kind
	Text  string
	Err   error
	Value any

	// ctxErr is ctx.Err() of a Canceled or Abandoned fault (context.Canceled or
	// context.DeadlineExceeded, whatever the cause is): errors.Is(fault, it) holds
	// next to errors.Is(fault, cause).
	ctxErr error
}

// Is makes errors.Is(fault, context.Canceled) / (fault, context.DeadlineExceeded)
// true for a Canceled or Abandoned fault whatever cause the context was ended
// with (Unwrap returns the cause). It compares with the context's own error
// only; no method of the cause or of any caller error runs here.
func (f *Fault) Is(target error) bool {
	if f == nil || f.ctxErr == nil || target == nil {
		return false
	}
	return sameError(f.ctxErr, target)
}

// sameError is a == b, false instead of a panic for two uncomparable values of
// one type.
func sameError(a, b error) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

// ValueIs reports whether the panic value is target, by identity: the same
// dynamic type and an equal value. It is false for a nil fault, for a Goexit or
// Canceled fault, and, instead of panicking, when the two values hold the same
// uncomparable type (comparing two such interface values panics in Go). Sites
// use it rather than f.Value == target.
func (f *Fault) ValueIs(target any) (same bool) {
	if f == nil || f.Kind != Panic {
		return false
	}
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return f.Value == target
}

// Error implements error.
func (f *Fault) Error() string {
	switch f.Kind {
	case Goexit:
		return f.What + " ended its goroutine (runtime.Goexit) without returning"
	case Canceled:
		if f.Err != nil {
			return f.What + ": " + cycleguard.BoundText(f.Err.Error())
		}
		return f.What + ": canceled"
	case Abandoned:
		// Never f.Err.Error(): the cause of a context may be caller code, and the
		// text says nothing the Kind does not (a test pins it).
		return f.What + ": abandoned (the context ended before the read of the error did)"
	}
	return f.What + " panicked: " + f.Text
}

// Unwrap returns the context cause of a Canceled fault, else nil.
func (f *Fault) Unwrap() error { return f.Err }

// newFault builds the fault for what recover returned. A nil value is a Goexit
// (a panic(nil) is a *runtime.PanicNilError, never nil), except under
// GODEBUG=panicnil=1, where recover also returns nil for panic(nil): the stack
// then says which of the two the deferred call is running under. It must be
// called from the deferred function that called recover.
func newFault(what string, rec any) *Fault {
	if rec == nil {
		if !panicNilRecovers() || endingInGoexit() {
			return &Fault{What: what, Kind: Goexit}
		}
		rec = new(runtime.PanicNilError) // panic(nil) under panicnil=1
	}
	return &Fault{What: what, Kind: Panic, Text: cycleguard.PanicText(rec), Value: rec}
}

// panicNilRecovers reports whether recover() returns nil for panic(nil) in this
// process (GODEBUG=panicnil=1, also set by a //go:debug line of the main package).
var panicNilRecovers = sync.OnceValue(func() (nilValue bool) {
	func() {
		defer func() { nilValue = recover() == nil }()
		panic(nil)
	}()
	return nilValue
})

// endingInGoexit reports whether the calling deferred function runs because the
// goroutine is in runtime.Goexit (and not in a panic). Only reached for a nil
// recover value under panicnil=1.
func endingInGoexit() bool {
	var buf [2048]byte
	return bytes.Contains(buf[:runtime.Stack(buf[:], false)], []byte("runtime.Goexit"))
}

// Go starts body on a new goroutine and calls done exactly once, on that
// goroutine, after body has ended: with nil when body returned, with the fault
// when it panicked or ended the goroutine. done is where the caller publishes
// the terminal state (closes channels, sets EOF, releases waiters); body must
// not do that in its own defers (see the package comment). done may be nil. A
// fault of done itself (panic or Goexit) is swallowed. done runs with no lock of
// the guard held and may call back into whatever started the goroutine.
//
// Cost: one goroutine, one deferred call, the closure the go statement needs.
func Go(what string, body func(), done func(*Fault)) {
	go run(what, body, done)
}

func run(what string, body func(), done func(*Fault)) {
	returned := false
	defer func() {
		var f *Fault
		if !returned {
			f = newFault(what, recover())
		}
		finish(f, done)
	}()
	body()
	returned = true
}

// finish calls done, swallowing a panic of it. A Goexit in done ends the
// goroutine, which is ending anyway: nothing runs after finish.
func finish(f *Fault, done func(*Fault)) {
	if done == nil {
		return
	}
	defer func() { _ = recover() }()
	done(f)
}

// Call runs fn on the current goroutine and returns the fault of a panic
// (nil: fn returned). A Goexit in fn cannot be survived here: the goroutine
// ends (see the package comment; use CallIsolated or a Worker when that
// matters). fn always runs: a Call is also the form of cleanup code.
//
// Cost: no allocation.
func Call(what string, fn func()) (fault *Fault) {
	returned := false
	defer func() {
		if !returned {
			fault = newFault(what, recover())
		}
	}()
	fn()
	returned = true
	return nil
}

// CallIsolated runs fn on a helper goroutine and waits for it. It survives
// both a panic and a Goexit of fn, and returns the fault.
//
// If ctx is already done, fn does not run and the result is a Canceled fault.
// If ctx ends while fn runs, CallIsolated returns a Canceled fault at once; fn is
// left to finish on its helper goroutine: it may still run (and have its
// effects) after CallIsolated returned. If fn then ends in a panic or a Goexit,
// late (may be nil) is called with the fault, exactly once, on the helper
// goroutine, guarded like done (a fault of late is swallowed); it is not called
// when fn returns normally, and never when CallIsolated returned fn's own result.
// If ctx is done when fn's result arrives, the result is the Canceled fault, not
// fn's: after a done context the caller must treat fn's effects as undecided
// (the approval function relies on this: no tool runs once the context is done);
// a fault of fn in that instant goes to late too, on a goroutine of its own
// (never on the caller's: a Goexit in late must not end it). When ctx is nil or
// never ends, fn has ended when CallIsolated returns, so consecutive calls of one
// goroutine run in order and never overlap the caller's later code.
//
// An fn that never returns keeps its helper goroutine for ever (nothing can
// stop a goroutine): the call itself still returns when ctx ends, so give such
// a call a ctx that can end.
//
// Cost: at most 4 allocations and one goroutine per call. Do not use it per
// chunk, token or value: use a Worker.
func CallIsolated(ctx context.Context, what string, fn func(), late func(*Fault)) *Fault {
	return callIsolated(ctx, what, fn, nil, late)
}

// runner is the work of an isolated call that is a method of a value the caller
// already allocated (Inspect's cell), so that it costs no closure.
type runner interface{ run() }

func callIsolated(ctx context.Context, what string, fn func(), r runner, late func(*Fault)) *Fault {
	var stop <-chan struct{}
	if ctx != nil {
		if ctx.Err() != nil {
			trace(evEntryDone, what, nil)
			return canceled(what, ctx)
		}
		stop = ctx.Done()
	}
	c := &isoCall{res: make(chan *Fault, 1)}
	go isolated(what, fn, r, late, c)
	return await(ctx, what, late, c, stop)
}

const (
	isoRunning int32 = iota
	isoDelivered
	isoAbandoned
)

// isoCall is the hand-over between a CallIsolated and its helper goroutine.
type isoCall struct {
	res   chan *Fault // room for the one result: the helper never blocks
	state atomic.Int32
}

// isoEvent names a point of an isolated call at which the test build can pause or
// count (see trace). No test hook is set in production: each point is one atomic
// load.
type isoEvent uint8

const (
	evEntryDone isoEvent = iota + 1 // ctx already done at entry: fn never starts
	evAwait                         // the caller is about to wait (before its select)
	evResLive                       // the result arrived first and ctx is live
	evResDone                       // the result arrived first (or with it) and ctx is done
	evStopWon                       // ctx ended first and the caller abandoned the helper
	evStopLost                      // ctx ended first but the helper was already delivering
	evDeliver                       // the helper won the hand-off, before it sends the result
)

// isoTraceFn is set by tests only.
var isoTraceFn atomic.Pointer[func(ev isoEvent, what string, c *isoCall)]

func trace(ev isoEvent, what string, c *isoCall) {
	if p := isoTraceFn.Load(); p != nil {
		(*p)(ev, what, c)
	}
}

// await waits for the helper's result or for the end of ctx; a result that
// arrives with ctx done is the ctx fault.
func await(ctx context.Context, what string, late func(*Fault), c *isoCall, stop <-chan struct{}) *Fault {
	trace(evAwait, what, c)
	select {
	case f := <-c.res:
		return arrived(ctx, what, late, f)
	case <-stop:
		if c.state.CompareAndSwap(isoRunning, isoAbandoned) {
			trace(evStopWon, what, c)
			return canceled(what, ctx) // the helper reports a late fault to late
		}
		trace(evStopLost, what, c)
		return arrived(ctx, what, late, <-c.res) // the helper was already delivering
	}
}

func arrived(ctx context.Context, what string, late func(*Fault), f *Fault) *Fault {
	if ctx != nil && ctx.Err() != nil {
		trace(evResDone, what, nil)
		if f != nil && late != nil {
			go callLate(late, f)
		}
		return canceled(what, ctx)
	}
	trace(evResLive, what, nil)
	return f
}

func isolated(what string, fn func(), r runner, late func(*Fault), c *isoCall) {
	var f *Fault
	returned := false
	defer func() {
		if !returned {
			f = newFault(what, recover())
		}
		if c.state.CompareAndSwap(isoRunning, isoDelivered) {
			trace(evDeliver, what, c)
			c.res <- f
			return
		}
		if f != nil {
			callLate(late, f) // abandoned: nobody waits for the result
		}
	}()
	if r != nil {
		r.run()
	} else {
		fn()
	}
	returned = true
}

// callLate calls late, swallowing a panic (a Goexit ends the goroutine, which is
// ending anyway).
func callLate(late func(*Fault), f *Fault) {
	if late == nil {
		return
	}
	defer func() { _ = recover() }()
	late(f)
}

func canceled(what string, ctx context.Context) *Fault {
	return &Fault{What: what, Kind: Canceled, Err: context.Cause(ctx), ctxErr: ctx.Err()}
}
