package websocket

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// r121badErr is an error of a caller's audio source (or the cause of a
// caller's context) whose one method faults.
type r121badErr struct {
	method string
	fault  func()
}

func (e r121badErr) Error() string {
	if e.method == "Error" {
		e.fault()
	}
	return "r121 caller error"
}
func (e r121badErr) Is(error) bool {
	if e.method == "Is" {
		e.fault()
	}
	return false
}
func (e r121badErr) As(any) bool {
	if e.method == "As" {
		e.fault()
	}
	return false
}
func (e r121badErr) Unwrap() error {
	if e.method == "Unwrap" {
		e.fault()
	}
	return nil
}

// SetErr is called from a run goroutine with the error of the caller's audio
// source or the cause of the caller's context. A fault of that error's methods
// must be the stream's error (the run's guard reports it) and must never leave
// the session's lock held: the guard's done records the fault through SetErr
// again, which then waited for ever.
func TestR121provSetErrOfACallerErrorDoesNotHoldTheLock(t *testing.T) {
	for _, method := range []string{"As", "Is", "Unwrap", "Error"} {
		for _, kind := range []string{"panic", "goexit"} {
			method, kind := method, kind
			t.Run(method+"/"+kind, func(t *testing.T) {
				fire := func() { panic("r121 boom") }
				if kind == "goexit" {
					fire = func() { runtime.Goexit() }
				}
				s := NewSession[r119Part](context.Background())
				s.Go("run", func() { s.SetErr(r121badErr{method: method, fault: fire}) })
				res := make(chan error, 1)
				go func() {
					_, err := s.Next()
					res <- err
				}()
				select {
				case err := <-res:
					if err == nil {
						t.Fatal("Next = nil, want the stream's error")
					}
					if f := guard.Call("inspect", func() { _ = err.Error(); _ = errors.Is(err, context.Canceled) }); f != nil {
						t.Fatalf("the stream's error faults when inspected: %v", f)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("HANG: the session never ended (the lock is still held)")
				}
			})
		}
	}
}
