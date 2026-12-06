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
// Inspect returns read's result and a nil fault; the zero result and one fault
// (Panic, Goexit) when read faulted; the zero result and a fault of Kind
// Abandoned when ctx ended first, without waiting for the helper: what the
// helper produces later is discarded inside the package, never observable by the
// caller. An Abandoned (and a Canceled) fault is errors.Is context.Canceled or
// context.DeadlineExceeded as ctx.Err() says AND errors.Is the cause the context
// was ended with (Unwrap returns the cause); its Error text never calls the
// cause. A nil error is not read (zero result, nil fault). A nil, Background,
// TODO or WithoutCancel ctx waits for read: the site's row says why that is
// right. Inspect is not for per-chunk or per-token paths and is not called with
// a lock held. Under GODEBUG=panicnil=1 a panic(nil) is still a Panic fault.
//
// Cost: ErrorText, ErrorIs and Inspect each cost the allocations of CallIsolated
// plus one (the hand-off cell): 5 against 4, measured and pinned.
//
// # What read may be (the shapes the lint accepts)
//
// The helper may still be running after Inspect returned, so read must write
// nothing the caller can see. The lint therefore accepts only this shape: the
// read argument of Inspect is a FUNCTION LITERAL written at the call (not a
// named function, a variable or a method value), it returns what it learned (a
// small struct for several answers), and its body uses no variable from outside
// the literal except values of basic, string or error type, declared before the
// call and only READ (no assignment, ++, &, range assignment, method call or
// field access). It reads the inspected error through its parameter:
//
//	type waitInfo struct{ own, benign bool }
//	info, f := guard.Inspect(ctx, "sandbox Wait error", err, func(e error) waitInfo {
//		var g *guard.Fault // declared inside: free to write
//		return waitInfo{errors.As(e, &g), errors.Is(e, context.Canceled)}
//	})
//
// A decision that has to be made before a later, riskier read (a protection
// check, then a text) is its own Inspect (or ErrorIs), so the decision survives
// a fault of the second read.
//
// # Passing the error on after inspecting it
//
// A site that inspected err still hands the ORIGINAL value on: return it, store
// it in a field or a named result, put it in a composite literal or a channel,
// or compare it with nil. Nothing else touches it outside read (no errors.Is /
// As / Unwrap, no err.Error(), no fmt, log or slog verb, no helper, no copy into
// a local variable, no type assertion): the lint fails each, and the only calls
// that may take it are the functions on the pass-through list in the lint, each
// with the reason it runs none of its methods. Never wrap it with %w (or a
// wrapper type whose Error calls the inner one) and then read the wrapper: that
// moves caller code to whoever formats the wrapper, and does not make it safe.
//
//	text := guard.ErrorText(ctx, "host tool error", err, "") // inspected once, here
//	return &hostToolFailure{err: err, text: text}               // passed on unchanged
//
// A caller that later formats the stored error (a logger, a UI) is a site of its
// own and inspects it the same way.
//
// # The rule for a fault of Inspect (fail closed)
//
// Inspect does not choose; the sites follow one rule. A decision that denies,
// cancels or protects (a write-protection check, an approval, a "was this our
// own cancel" test that gates a security-relevant path) FAILS CLOSED on any fault,
// Abandoned included: "the error could not be read" is "not allowed", "protected",
// "denied", never "allowed". A classification that only picks a message or a log
// line keeps the earlier value (the error as it was, a fixed text) on any fault.
// Every site is a row of inspect_sites.tsv with what bounds its ctx and which of
// fail-closed, fixed-text or keep-earlier-value it does.
//
// # Outside the lints
//
// The lints read one function body, on resolved identities (an aliased import,
// a dot import or guard.Inspect[T] is the same site; a method value or a
// variable holding an entry point is itself a finding). They cannot see, and the
// rules below are the reviewer's: (1) a lock held by a CALLER of the function
// that inspects (the lint sees only locks, lock-named helpers, channel
// semaphores and sync.Once functions inside one body); (2) a function the read
// literal CALLS that writes shared state (the literal itself writes nothing
// outside; its callees are trusted to be pure reads); (3) a different function
// that later formats the error the inspecting function returned or stored; (4) a
// read that starts a goroutine which goes on mutating a value it returned. Each
// is pinned as "not seen" in the plants so that a lint which learns one must
// change this paragraph.
//
// # Goexit and Call
//
// Surviving a Goexit on the current goroutine is impossible in Go: the
// goroutine ends. Call recovers panics only. A Goexit inside Call ends the
// calling goroutine, which must have been started by Go so that its done
// receives a Fault of Kind Goexit (named by Go's what, not Call's). Where that
// cannot be arranged, use CallIsolated or a Worker.
package guard
