// Package guarded runs caller-supplied functions on a goroutine the SDK
// started so that neither a panic nor runtime.Goexit (t.Fatal in a test
// callback) in the caller's code ends the SDK goroutine or the process: both
// come back as an error (round 118 harness).
package guarded

import (
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// RunCaller runs fn on its own goroutine and waits for it. A panic is
// "<what> panicked: <value>"; a function that ends its goroutine without
// returning is "<what> ended its goroutine (runtime.Goexit)". The value of a
// panic is printed with the cycle guard (a self-referencing value or an error
// whose Error method panics cannot end the process while it is being reported).
func RunCaller[T any](what string, fn func() (T, error)) (T, error) {
	type outcome struct {
		v   T
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		sent := false
		defer func() {
			var zero T
			if r := recover(); r != nil {
				ch <- outcome{zero, fmt.Errorf("%s panicked: %s", what, cycleguard.PanicText(r))}
			} else if !sent {
				ch <- outcome{zero, fmt.Errorf("%s ended its goroutine (runtime.Goexit)", what)}
			}
		}()
		v, err := fn()
		sent = true
		ch <- outcome{v, err}
	}()
	o := <-ch
	return o.v, o.err
}

// Run is RunCaller for a function with no result.
func Run(what string, fn func()) error {
	_, err := RunCaller(what, func() (struct{}, error) { fn(); return struct{}{}, nil })
	return err
}
