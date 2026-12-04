package providerutils

import (
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// FaultError is the error a guarded call reports: what names the caller code
// ("audio source", "response body Close"), r is the recovered panic value, and
// goexit is true when the code ended its goroutine with runtime.Goexit (what
// testing.T.Fatal does) instead of returning.
func FaultError(what string, r interface{}, goexit bool) error {
	if goexit {
		return errors.New(what + " ended its goroutine (runtime.Goexit) without returning")
	}
	return cycleguard.Errorf("%s panicked: %s", what, cycleguard.Sprint(r))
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
