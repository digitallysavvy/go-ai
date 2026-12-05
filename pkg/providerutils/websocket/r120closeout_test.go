package websocket

import (
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// Round 120 closeout: the caller-code cleanups of a run (a source's Cancel) are
// registered with AtEnd and run by the guard's done: after the fault of the run
// is recorded and the session context is cancelled, last registered first, each
// isolated, before the parts close. A reader can therefore never see the end of
// the stream before the cleanups ran, and a cleanup that faults (any value,
// runtime.Goexit) neither ends the goroutine nor keeps the parts open.
func TestR120closeoutAtEndOrderAndCause(t *testing.T) {
	s := NewSession[int](context.Background())
	var mu sync.Mutex
	var got []string
	var errAtCleanup error
	var ctxDoneAtCleanup bool
	var causeSeen error = errors.New("unset")
	s.Go("run", func() {
		s.AtEnd(func(error) { mu.Lock(); got = append(got, "first-registered"); mu.Unlock() })
		s.AtEnd(func(cause error) {
			mu.Lock()
			got = append(got, "second-registered")
			errAtCleanup = s.Err()
			ctxDoneAtCleanup = s.Context().Err() != nil
			causeSeen = cause
			mu.Unlock()
		})
		panic("run fault")
	})
	for {
		_, err := s.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				t.Fatal("the run faulted and the reader saw a clean end")
			}
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "second-registered" || got[1] != "first-registered" {
		t.Fatalf("cleanup order = %v, want last registered first", got)
	}
	if errAtCleanup == nil {
		t.Fatal("the fault was not recorded before the cleanups ran")
	}
	if !ctxDoneAtCleanup {
		t.Fatal("the session context was not cancelled before the cleanups ran")
	}
	if causeSeen != nil {
		t.Fatalf("cause = %v, want nil (the context was alive when the run ended)", causeSeen)
	}
}

func TestR120closeoutAtEndCauseOfACancelledContext(t *testing.T) {
	parent, cancel := context.WithCancelCause(context.Background())
	s := NewSession[int](parent)
	want := errors.New("the caller's reason")
	got := make(chan error, 1)
	s.Go("run", func() {
		s.AtEnd(func(cause error) { got <- cause })
		cancel(want)
		<-s.Context().Done()
	})
	select {
	case c := <-got:
		if !errors.Is(c, want) {
			t.Fatalf("cause = %v, want %v", c, want)
		}
	case <-time.After(60 * time.Second): // failure net only
		t.Fatal("the cleanup never ran")
	}
}

func TestR120closeoutAtEndFaultKinds(t *testing.T) {
	kinds := map[string]func(){
		"panic-string": func() { panic("cleanup boom") },
		"panic-nil":    func() { panic(nil) }, //nolint:govet
		"goexit":       func() { runtime.Goexit() },
	}
	for _, pv := range panicvals.All() {
		v := pv.V
		kinds[pv.Name] = func() { panic(v) }
	}
	for name, fire := range kinds {
		for _, runFaults := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				s := NewSession[int](context.Background())
				second := make(chan struct{})
				s.Go("run", func() {
					s.AtEnd(func(error) { close(second) }) // registered first: runs last
					s.AtEnd(func(error) { fire() })        // registered last: runs first and faults
					if runFaults {
						panic("run fault")
					}
				})
				done := make(chan error, 1)
				go func() {
					for {
						if _, err := s.Next(); err != nil {
							done <- err
							return
						}
					}
				}()
				select {
				case err := <-done:
					if !runFaults && err == nil {
						t.Fatal("no terminal result")
					}
					// a fault of a cleanup is the stream's error when the run had none
					var f *guard.Fault
					if !runFaults && !errors.As(s.Err(), &f) {
						t.Fatalf("Err = %v, want the fault of the cleanup", s.Err())
					}
				case <-time.After(60 * time.Second): // failure net only
					t.Fatal("HANG: the parts never closed")
				}
				select {
				case <-second:
				default:
					t.Fatal("a faulting cleanup skipped the one registered before it")
				}
			})
		}
	}
}
