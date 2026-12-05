// Package guard is the one way the SDK runs caller-supplied code (a model, a
// transport, a tool, a callback, a Conn, an approval function) on a goroutine
// it owns, so that neither a panic nor runtime.Goexit (what testing.T.Fatal
// does) in the caller's code ends the process, ends an SDK goroutine early, or
// leaves a waiter blocked for ever.
//
// It is internal (not importable by users) and depends on the standard
// library and pkg/internal/cycleguard only.
//
// # The contract in plain words
//
//   - A fault is a panic of any value (an error, a string, panic(nil), a value
//     whose own Error or String method panics or calls Goexit) or a Goexit. Both
//     become one *Fault: What (the name the site gave), Kind (Panic, Goexit),
//     Text (the panic value printed by cycleguard.PanicText; never a stack; empty
//     for a Goexit). *Fault implements error; errors.As finds it. A normal
//     return is never a fault.
//   - A fault is reported exactly once, and a report is never made twice at
//     once for one guarded run.
//   - Order: the guard owns the terminal publish. Go calls done after the body
//     has ended, with the fault (nil for a normal end). done is the one place
//     where the caller closes channels, sets EOF, releases waiters. A body must
//     not publish terminal state in its own defers: its defers run before the
//     guard has seen the fault, so a reader released there would see "success"
//     for a body that faulted (the round-119 flaw P1 / P7). A lint in this
//     package (TestGuardLintNoTerminalPublishInBodyDefer) fails the build for a
//     body handed to guard.Go that closes a channel, calls Done, sets EOF or
//     cancels its owner's context (s.cancel()) in a defer.
//   - A fault inside done, inside a Worker's report function or inside the late
//     callback of CallIsolated is swallowed (the only silence the package allows); it never ends the process, never
//     leaves the guard's state half updated and never keeps a waiter blocked.
//   - Re-entry: the guard holds no lock while caller code or done runs.
//     Caller code may call Cancel, Close, Send, a second guard call, even
//     Worker.Do on its own worker (see Worker).
//   - Cost: Go adds no allocation to a bare "go func(){ defer ...; body() }()"; Call
//     allocates nothing; CallIsolated allocates at most 4 times and starts one
//     goroutine per call; Worker.Do and DoCtx allocate nothing.
//   - No clock anywhere: nothing here sleeps, times out or reads the time.
//
// # Which form for which site
//
//	| The site is...                                              | Use                      |
//	|-------------------------------------------------------------|--------------------------|
//	| a goroutine the SDK starts, which runs caller code and ends | Go(what, body, done)     |
//	| a stream / session / turn (done closes channels, sets EOF)  |                          |
//	| caller code called on the current SDK goroutine, where only | Call(what, fn)           |
//	| a panic must be survived, or that goroutine was itself      |                          |
//	| started by Go (a Goexit is then reported by that Go)        |                          |
//	| caller code whose Goexit must be survived on a goroutine    | CallIsolated(ctx, what,  |
//	| that must go on (an approval function, a close path), or    | fn, late)                |
//	| that must stop waiting when ctx ends; NOT per chunk / token |                          |
//
// # The hot-path pattern
//
// An SDK goroutine that hands many items to caller code (the fx dispatcher
// delivering parts to Emit) is started with Go, calls Call per item (a few ns,
// no allocation), and lets done restart it after a Goexit:
//
//	func (d *D) start()  { Go("dispatcher", d.loop, d.done) }
//	func (d *D) loop()   { for d.next < len(d.items) { i := d.next; d.next++; Call("emit", func() { emit(d.items[i]) }) } }
//	func (d *D) done(f *Fault) { record(f); if d.next < len(d.items) { d.start() } else { close(d.fin) } }
//
// A panic comes back from Call; a Goexit ends the loop and reaches done as a
// Fault of Kind Goexit. The item is counted before the call so a Goexit never
// repeats it. TestGuardHotPathDispatcher proves order, no loss, no duplicate, one
// fault per faulty item.
//
// For a hot path that needs Goexit survival on every item (the fx dispatcher,
// the bridge channel's frame guard, the harness delivery worker, the read of
// every stream chunk) use a Worker, the pooled long-lived form of
// CallIsolated: one goroutine for any number of ordered calls. Worker.DoCtx is
// Worker.Do that gives up when a context ends (a per-chunk read with a
// timeout). To pass per-call data without allocating, store it in a field of
// the owner and hand Do a method value made once.
//
// # Caller code in a defer of a guarded body
//
// The rule is: none. A deferred call of caller code (a Cancel, a release hook, a
// callback, anything the SDK did not write) inside a body handed to Go runs
// while the goroutine is panicking or ending in Goexit, before the guard has
// seen the fault, and may itself panic or Goexit. Terminal state goes in done;
// caller code that must run at the end runs in done through CallIsolated or
// Call. The lint (TestGuardLintNoTerminalPublishInBodyDefer) flags a deferred
// close, Done, EOF setter, release / finish / settle, Cancel, Broadcast or send,
// a helper that does one of those, and says so. It runs over the whole module
// and follows a passthrough: a function or method one of whose func parameters
// flows into the body of Go (directly, through a literal that only calls it, or
// through another passthrough, like websocket.Session.Go) is a passthrough, and
// every body handed to it anywhere is checked as a guarded body; an argument it
// cannot resolve needs an allow row with a reason. Only the body's own defers
// are checked (the enforced depth is 0); a body that is just func() { s.run() }
// hides the defers of run: GUARD_LINT_DEPTH=1 (exploratory) follows the callees
// of a body that many levels and prints what a deeper rule would say about a
// tree.
//
// # Rooting
//
// A goroutine that reaches caller code must be ROOTED in Go or in a Worker: a
// Call under a bare go statement does not count as guarded (a Goexit there ends
// that goroutine unreported). The typed scans at migration time enforce it.
//
// # Worker and Close
//
// Close returns at once and never waits for caller code. From its start every
// Do / DoCtx / DoUntil whose fn has not started returns Canceled with ErrStopped
// without running fn, queued calls and later calls alike, without waiting for
// the call in flight; that call runs to its end and its caller gets its real
// result. CloseWait(ctx) is Close and then a wait until no fn is running, for an
// owner that must know before it frees what caller code may touch; called from
// inside the worker's own call it returns nil at once.
//
// # Two traps at the call site
//
// A nil *Fault stored in an error variable is a non-nil error: test "f != nil"
// before converting (the fault methods are on the pointer; the functions return
// the pointer, never an error interface).
//
// A Go with a nil done drops the fault of its body and releases nobody: the
// release of the waiters the old helper handed back as a channel belongs in
// done (TestGuardLintGoHasDone fails a call site that passes nil). A Worker
// must come from NewWorker (a nil or zero Worker panics saying so; Close of one
// is a no-op) and must not be copied (go vet reports it).
//
// With GODEBUG=panicnil=1 (not the default) a panic(nil) is indistinguishable
// from a Goexit and reads as one.
//
// Fault.Error is one text for every site. A site whose existing tests pin its
// own wording builds the error from What, Kind and Text instead.
//
// # Goexit and Call
//
// Surviving a Goexit on the current goroutine is impossible in Go: the
// goroutine ends. Call recovers panics only. A Goexit inside Call ends the
// calling goroutine, which must have been started by Go so that its done
// receives a Fault of Kind Goexit (named by Go's what, not Call's). Where that
// cannot be arranged, use CallIsolated or a Worker.
package guard
