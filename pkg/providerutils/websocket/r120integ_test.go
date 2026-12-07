package websocket

import (
	"context"
	"errors"
	"io"
	"runtime"
	"testing"
	"time"
)

// Round 120 integration: the documented split between a Cancel that FAULTS
// (TestR120closeoutAtEndFaultKinds: it never keeps Next or Close waiting) and a
// Cancel that never RETURNS, now that the source's Cancel is an AtEnd cleanup
// run by the guard's done. A cleanup that never returns keeps the parts open:
// a waiting Next stays blocked, a cancelled caller context does not release it
// (the run ended on it already), the consumer's own Close does, at once, with
// the recorded error, else io.EOF; Close and Err never wait. When the cleanup
// finally returns the stream ends.
func TestR120integAtEndCleanupThatNeverReturns(t *testing.T) {
	cells := 0
	for _, runFaults := range []bool{false, true} {
		for _, late := range []bool{false, true} {
			cells++
			parent, cancelParent := context.WithCancel(context.Background())
			s := NewSession[r119Part](parent)
			entered := make(chan struct{})
			unblock := make(chan struct{})
			s.Go("run", func() {
				s.AtEnd(func(error) { close(entered); <-unblock }) // the source's Cancel
				if runFaults {
					panic("run fault")
				}
				<-s.Context().Done()
			})
			res := make(chan error, 1)
			next := func() {
				_, err := s.Next()
				res <- err
			}
			if !late {
				go next()
			}
			cancelParent() // the caller's context ends: the run ends, the cleanup blocks
			<-entered
			if !late {
				for i := 0; i < 1000; i++ {
					runtime.Gosched()
				}
				select {
				case err := <-res:
					t.Fatalf("runFaults=%v: Next returned %v while the cleanup had not returned (a cancelled context released it)", runFaults, err)
				default:
				}
			}
			r120integWithin(t, "Err", func() { _ = s.Err() })
			r120integWithin(t, "Close", func() { _ = s.Close() })
			if late {
				go next()
			}
			var err error
			select {
			case err = <-res:
			case <-time.After(20 * time.Second): // a failure bound
				t.Fatalf("HANG: runFaults=%v late=%v: Close did not release Next", runFaults, late)
			}
			if runFaults {
				if err == nil || errors.Is(err, io.EOF) {
					t.Fatalf("late=%v: Next = %v, want the recorded run fault", late, err)
				}
			} else if !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
				t.Fatalf("late=%v: Next = %v, want io.EOF or the recorded cancel", late, err)
			}
			close(unblock)
		}
	}
	t.Logf("%d cells", cells)
}

func r120integWithin(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second): // a failure bound, not an assertion of speed
		t.Fatalf("HANG: %s waited for the cleanup", what)
	}
}
