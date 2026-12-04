package providerutils

import (
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Fault is the error a guarded call reports: What names the caller code
// ("audio source", "response body Close"); PanicText is the text of the
// recovered panic value (formatted without trusting the value: a value whose
// own Error or String panics, or that contains itself, is safe); Goexit is
// true when the code ended its goroutine with runtime.Goexit (what
// testing.T.Fatal does) instead of returning.
type Fault struct {
	What      string
	PanicText string
	Goexit    bool
}

func (f *Fault) Error() string {
	if f.Goexit {
		return f.What + " ended its goroutine (runtime.Goexit) without returning"
	}
	return f.What + " panicked: " + f.PanicText
}

// FaultError builds the *Fault for a recovered value r (goexit: the code did
// not return and nothing was recovered).
func FaultError(what string, r interface{}, goexit bool) error {
	if goexit {
		return &Fault{What: what, Goexit: true}
	}
	return &Fault{What: what, PanicText: cycleguard.PanicText(r)}
}

// RunGuarded calls fn on the calling goroutine and reports a fault of the
// caller-supplied code inside it: a panic of any value (nil included) is
// recovered, and a runtime.Goexit is detected from the deferred exit; either
// way report is called exactly once with the error (FaultError). A Goexit
// goes on unwinding after report returns (a runtime.Goexit cannot be
// stopped), so the caller's own deferred calls still run. report runs in the
// deferred exit and must not block; a panic inside report is dropped.
//
// Use it at the top of a goroutine the SDK starts, or around the one call of
// the caller's code, where nothing above can recover a panic: without it a
// panic ends the process and a Goexit skips whatever fn did after the call
// (a result send, a close), so whoever waits for it blocks for ever.
func RunGuarded(what string, fn func(), report func(error)) {
	returned := false
	defer func() {
		r := recover()
		if r == nil && returned {
			return
		}
		if report == nil {
			return
		}
		defer func() { _ = recover() }()
		report(FaultError(what, r, r == nil))
	}()
	fn()
	returned = true
}

// GoGuarded starts fn on a new goroutine under RunGuarded.
func GoGuarded(what string, report func(error), fn func()) {
	go RunGuarded(what, fn, report)
}
