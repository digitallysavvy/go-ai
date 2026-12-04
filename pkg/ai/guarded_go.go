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
			if r := recover(); r != nil {
				done(fmt.Errorf("%s panicked: %s", what, cycleguard.Sprint(r)))
			} else if !returned {
				done(errors.New(what + " ended its goroutine without returning"))
			} else {
				done(nil)
			}
		}()
		fn()
		returned = true
	}()
}
