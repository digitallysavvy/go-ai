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
//	| an error value caller code returned, whose methods must be  | Inspect / ErrorText /    |
//	| read (Is, As, Unwrap, Error)                                | ErrorIs (see below)      |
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
// cannot resolve needs an allow row with a reason. The enforced depth is 1: the
// body's own defers and those of the functions it calls (same package, by name,
// so a name collision needs an allowTerminal row with its reason);
// GUARD_LINT_DEPTH overrides it.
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
// # Reading the error caller code returned: Inspect
//
// An error value that came back from caller code (a tool, a credential
// function, a MarshalJSON, an io.Reader, a RoundTripper, a sandbox) has methods
// (Error, Is, As, Unwrap, Format, String) that are caller code too: errors.Is,
// errors.As, errors.Unwrap, err.Error() and an fmt verb run them, and they may
// panic, call runtime.Goexit or block. A site reads such an error ONLY through
//
//	Inspect(ctx, what, err, read)   // read(err) runs on a helper goroutine
//	ErrorText(ctx, what, err, fallback)
//	ErrorIs(ctx, what, err, target)
//
// and never touches it again outside read (a lint fails errors.Is / As / Unwrap,
// err.Error() and an fmt verb on an inspected error). Inspect returns read's
// result and a nil fault; the zero result and one fault (Panic, Goexit) when read
// faulted; the zero result and a fault of Kind Abandoned when ctx ended first,
// without waiting for the helper: what the helper produces later is discarded
// inside the package, never observable by the caller. read returns what it
// learned and writes no captured variable (it may run after Inspect returned; a
// lint fails an assignment or an address-of of a captured variable). A nil error
// is not read. A nil or Background ctx waits for read: the site's row says why
// that is right. Inspect is not for per-chunk or per-token paths and is not
// called with a lock held.
//
// Every site is a row of inspect_sites.tsv with what bounds its ctx and what it
// does on a fault.
//
// # The rule for a fault of Inspect (fail closed)
//
// Inspect does not choose; the sites follow one rule. A decision that denies,
// cancels or protects (a write-protection check, an approval, a "was this our
// own cancel" test that gates a security-relevant path) FAILS CLOSED on any fault,
// Abandoned included: "the error could not be read" is "not allowed", "protected",
// "denied", never "allowed". A classification that only picks a message or a log
// line keeps the earlier value (the error as it was, a fixed text) on any fault.
// The row of a site names which of fail-closed, fixed-text or keep-earlier-value
// it is.
//
// # Goexit and Call
//
// Surviving a Goexit on the current goroutine is impossible in Go: the
// goroutine ends. Call recovers panics only. A Goexit inside Call ends the
// calling goroutine, which must have been started by Go so that its done
// receives a Fault of Kind Goexit (named by Go's what, not Call's). Where that
// cannot be arranged, use CallIsolated or a Worker.
package guard
