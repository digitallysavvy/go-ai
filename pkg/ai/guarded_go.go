package ai

import (
	"errors"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// goGuarded runs fn, which calls a caller-supplied function (a model, a
// transport, a callback), on a new goroutine and calls done exactly once: with
// nil when fn returned, with an error when fn panicked, and with an error when
// fn ended the goroutine with runtime.Goexit. Without it a panic in the
// caller's function ends the process from this goroutine, and a Goexit skips
// whatever fn does after the call (a result send, a WaitGroup handover), so
// the goroutine waiting for it blocks for ever.
//
// done runs on the new goroutine, in fn's deferred exit; it must not block.
func goGuarded(what string, fn func(), done func(err error)) {
	go func() {
		returned := false
		defer func() {
			r := recover()
			delivered := false
			// A panic value whose own text method calls runtime.Goexit ends
			// this deferred call before done runs: the nested defer still
			// delivers one error.
			defer func() {
				if !delivered {
					done(errors.New(what + " panicked with a value whose text ended the goroutine"))
				}
			}()
			switch {
			case r != nil:
				err := fmt.Errorf("%s panicked: %s", what, cycleguard.PanicText(r))
				delivered = true
				done(err)
			case !returned:
				delivered = true
				done(errors.New(what + " ended its goroutine without returning"))
			default:
				delivered = true
				done(nil)
			}
		}()
		fn()
		returned = true
	}()
}
