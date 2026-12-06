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
// GODEBUG=panicnil=1 is supported best effort, see "# GODEBUG=panicnil=1".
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
//	Inspect(ctx, what, err, read)           // read(err) runs on a helper goroutine
//	InspectWith(ctx, what, err, arg, read)  // read(err, arg): a local input, by value
//	ErrorText(ctx, what, err, fallback)
//	ErrorIs(ctx, what, err, target)         // ErrorText and ErrorIs are built on these
//
// They return read's result and a nil fault; the zero result and one fault
// (Panic, Goexit) when read faulted; the zero result and a fault of Kind
// Abandoned when ctx ended first, without waiting for the helper: what the
// helper produces later is discarded inside the package, never observable by the
// caller. An Abandoned (and a Canceled) fault is errors.Is context.Canceled or
// context.DeadlineExceeded as ctx.Err() says AND errors.Is the cause the context
// was ended with (Unwrap returns the cause); its Error text never calls the
// cause. A nil error is not read (zero result, nil fault). A nil, Background,
// TODO or WithoutCancel ctx waits for read: the site's row says why that is
// right. They are not for per-chunk or per-token paths and are not called with a
// lock held. ErrorText returns at most MaxErrorText bytes, valid UTF-8, a copy.
//
// Cost: each costs the allocations of CallIsolated plus one (the hand-off cell):
// 5 against 4, measured and pinned (TestGuardInspectAllocationBound).
//
// # What read may be (the shapes the lint accepts)
//
// The helper may still be running after the call returned, so read must write
// nothing the caller can see and must not share a variable with it. The rule is
// structural: the read argument is a FUNCTION LITERAL written at the call (not a
// named function, a variable or a method value), and it captures NOTHING
// function-local. Inside it only its own parameters and locals, and
// package-level identifiers, may be referenced: constants, types and functions,
// and of the package-level VARIABLES only those of type error that the package
// never assigns outside their declaration (sentinels); any other package-level
// variable is refused (the lint resolves the standard packages it reads from
// source; a variable of any OTHER imported package is unresolved: when only read
// it is not seen, so such a package variable is assumed to be an immutable
// sentinel or constant, while a write through its selector, pkg.X = ..., op=, ++,
// &pkg.X, an element or field assignment, delete / clear / copy, is refused
// whatever the lint can resolve). It reads the inspected
// error through its parameter and returns what it learned (a small struct for
// several answers):
//
//	type waitInfo struct{ own, benign bool }
//	info, f := guard.Inspect(ctx, "sandbox Wait error", err, func(e error) waitInfo {
//		var g *guard.Fault // declared inside: free to write
//		return waitInfo{errors.As(e, &g), errors.Is(e, context.Canceled)}
//	})
//
// A local input goes through InspectWith: arg is passed by value at the call and
// handed to read, which stays a literal that captures nothing. The type of arg is
// a basic type, a string, or a struct or array of those (checked by the lint):
// NOT an error and not any interface (either can hold a pointer the caller
// writes later), and not a pointer, map, slice, channel or function. ErrorIs's
// target is the one exception: it is an error, but it is used only by errors.Is
// inside this package, never read by caller code.
//
//	n, f := guard.InspectWith(ctx, "reply", err, limit, func(e error, max int) int {
//		return min(len(e.Error()), max)
//	})
//
// A decision that has to be made before a later, riskier read (a protection
// check, then a text) is its own call (ErrorIs, then Inspect), so the decision
// survives a fault of the second read.
//
// # Passing the error on after inspecting it
//
// A site that inspected err still hands the ORIGINAL value on: return it, store
// it in a field or a named result, put it in a composite literal or a channel,
// compare it with nil, assign to the variable. What the lint refuses, after the
// call and in the same function body, is the same identifier as the receiver of
// a method call (err.Error(), the method value err.Error), an argument of
// errors.Is / As / Unwrap / Join, an operand of an fmt, log or slog call (also an argument of a method of a
// *log.Logger or *slog.Logger), or type
// asserted / type-switched: each runs a method of caller code on this goroutine.
// Never wrap the error with %w (or a wrapper type whose Error calls the inner
// one) and then read the wrapper: that moves caller code to whoever formats the
// wrapper, and does not make it safe.
//
//	text := guard.ErrorText(ctx, "host tool error", err, "") // inspected once, here
//	return &hostToolFailure{err: err, text: text}            // passed on unchanged
//
// A caller that later formats the stored error (a logger, a UI) is a site of its
// own and inspects it the same way.
//
// # The rule for a fault of Inspect (fail closed)
//
// The calls do not choose; the sites follow one rule. A decision that denies,
// cancels or protects (a write-protection check, an approval, a "was this our
// own cancel" test that gates a security-relevant path) FAILS CLOSED on any fault,
// Abandoned included: "the error could not be read" is "not allowed", "protected",
// "denied", never "allowed". A classification that only picks a message or a log
// line keeps the earlier value (the error as it was, a fixed text) on any fault.
// Every site is a row of inspect_sites.tsv with what bounds its ctx and which of
// fail-closed, fixed-text or keep-earlier-value it does. A row may always say
// "unbounded: <why>"; the lint refuses a row that does not when it can see a ctx
// that never ends. A ctx read from a struct field: the row names the field and
// says who sets it.
//
// # Outside the lints
//
// The lints read ONE function body on resolved identities (an aliased import, a
// dot import or guard.Inspect[T] is the same site; a method value or a variable
// holding an entry point is itself a finding). They do not follow values: an alias
// of the error (a copy into a local, a field, a slice or map element, a struct
// copy), an inspected field or index, a helper that is handed the error, a
// function that later formats what the inspecting function returned or stored,
// a goroutine started with it. Those are NOT these lints' job: the whole-module
// analyzer pkg/internal/analyzers/callerreach (branch oct27-analyzers) follows
// values across functions and is the check for them. Also out of reach of the
// lint of locks: a lock held by a CALLER of the function that inspects, a
// sync.Once reached through a type of another package. And of the lint of read:
// a function the read literal CALLS that writes shared state (the literal itself
// writes nothing outside; its callees are trusted to be pure reads), and a write
// through the literal's own error parameter (e.(*B).n = 1): the caller's error
// value belongs to the caller. Locks are identified by TYPE (a Lock, RLock or
// TryLock call on a value with Lock and Unlock methods, sync.Once.Do; a TryLock
// in any expression position counts as a lock held from there until the next
// Unlock of the same receiver, conservatively): a
// lock-named helper, a channel used as a semaphore, and a lock of a type the lint
// cannot resolve are not seen. Each of
// these is pinned as "not seen" in the plants, so a lint that learns one must
// change this paragraph.
//
// # GODEBUG=panicnil=1
//
// By default a panic(nil) is a *runtime.PanicNilError and every form reports it
// as Kind Panic. With GODEBUG=panicnil=1 (or a //go:debug line) recover returns
// nil for panic(nil), the same as for a Goexit, and the guard tells them apart
// by asking the stack whether a Goexit is unwinding. Supported best effort:
//   - Kind Panic: a panic(nil) in the guarded function of Go, Call, CallIsolated,
//     Inspect and Worker.Do, in any nesting that is not inside a Goexit.
//   - May report Kind Goexit instead: a panic(nil) that Call or a nested Worker.Do
//     recovers while the goroutine is already unwinding a Goexit.
//   - Never changed by it: a Worker has exactly one loop goroutine while it is
//     open, whatever Kind a fault was given (the goroutine's own exit starts its
//     replacement), and Go, CallIsolated and Inspect report each fault once.
//
// Changing GODEBUG at run time (os.Setenv after the first fault) is out of scope:
// the setting is read once.
//
// # Goexit and Call
//
// Surviving a Goexit on the current goroutine is impossible in Go: the
// goroutine ends. Call recovers panics only. A Goexit inside Call ends the
// calling goroutine, which must have been started by Go so that its done
// receives a Fault of Kind Goexit (named by Go's what, not Call's). Where that
// cannot be arranged, use CallIsolated or a Worker.
package guard
