package websocket

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r119Part = provider.TranscriptionStreamPart

// r119Run is the shape of every provider's run goroutine: the deferred calls
// of the real runs (cancel, close the parts) and then a fault of the body.
func r119Run(s *Session[r119Part], fault func()) func() {
	return func() {
		defer s.CloseParts()
		defer s.CancelContext()
		fault()
	}
}

// Round 119: a fault of the run goroutine is the stream's error for a
// consumer that is already waiting in Next, never a clean io.EOF (the run's
// deferred CloseParts runs before the guard's report).
func TestR119providersRunFaultIsNotAnEOF(t *testing.T) {
	faults := map[string]func(){
		"panic":  func() { panic("run fault") },
		"goexit": func() { runtime.Goexit() },
	}
	n := 0
	for name, fault := range faults {
		for i := 0; i < 300; i++ {
			n++
			s := NewSession[r119Part](context.Background())
			res := make(chan error, 1)
			go func() { _, err := s.Next(); res <- err }()
			runtime.Gosched()
			s.Go("run", r119Run(s, fault))
			err := <-res
			if err == nil || errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "run") {
				t.Fatalf("%s #%d: Next = %v, want the fault of run", name, i, err)
			}
		}
	}
	t.Logf("%d runs", n)
}

// Round 119: the faults of the goroutines of one session, every non-empty
// subset of {run, pump, reader} x {panic, runtime.Goexit} x {consumer waiting,
// consumer late}: every goroutine ends, the session context is cancelled,
// Next returns one of the faults (never a clean EOF, never the cancel the
// guard itself caused), the same error on every later call, and Err agrees.
func TestR119providersSessionFaultSubsets(t *testing.T) {
	names := []string{"run", "pump", "reader"}
	kinds := map[string]func(){
		"panic":  func() { panic("fault") },
		"goexit": func() { runtime.Goexit() },
	}
	cells := 0
	for mask := 1; mask < 8; mask++ {
		for kind, fault := range kinds {
			for _, waiting := range []bool{true, false} {
				cells++
				s := NewSession[r119Part](context.Background())
				var started, ended sync.WaitGroup
				body := func(i int) func() {
					return func() {
						defer ended.Done()
						started.Done()
						if mask&(1<<i) != 0 {
							started.Wait() // all bodies are running before any faults
							fault()
						}
						<-s.Context().Done()
					}
				}
				started.Add(3)
				ended.Add(3)
				res := make(chan error, 1)
				if waiting {
					go func() { _, err := s.Next(); res <- err }()
				}
				s.Go("run", func() {
					defer s.CloseParts()
					defer s.CancelContext()
					body(0)()
				})
				s.Go("pump", body(1))
				s.Go("reader", body(2))
				var err error
				if waiting {
					err = <-res
				} else {
					_, err = s.Next()
				}
				label := kind + "/" + strings.Join(maskNames(names, mask), "+")
				var f *providerutils.Fault
				if !errors.As(err, &f) {
					t.Fatalf("%s waiting=%v: Next = %v, want a fault", label, waiting, err)
				}
				if f.Goexit != (kind == "goexit") {
					t.Fatalf("%s: fault %v has the wrong kind", label, f)
				}
				ended.Wait()
				if s.Context().Err() == nil {
					t.Fatalf("%s: context not cancelled", label)
				}
				for k := 0; k < 3; k++ {
					_, err2 := s.Next()
					if err2 != err && err2.Error() != err.Error() {
						t.Fatalf("%s: Next #%d = %v, first was %v", label, k, err2, err)
					}
				}
				if e := s.Err(); e == nil || e.Error() != err.Error() {
					t.Fatalf("%s: Err = %v, Next = %v", label, e, err)
				}
				_ = s.Close()
			}
		}
	}
	t.Logf("%d cells", cells)
}

func maskNames(names []string, mask int) []string {
	var out []string
	for i, n := range names {
		if mask&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return out
}

func r119within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second): // a failure bound, not an assertion of speed
		t.Fatalf("HANG: %s", what)
	}
}

// Round 119 (coordinator item 2): the run goroutine is stuck in its last
// deferred call (the caller source's Cancel never returns). A consumer blocked
// in Next, or arriving later, is released by Close or by its own context with
// an error that is not io.EOF; Err and Close return at once; when Cancel finally
// returns the stream ends normally.
func TestR119providersBlockedCancelReleasesTheConsumer(t *testing.T) {
	type release func(s *Session[r119Part], cancelParent context.CancelCauseFunc)
	cause := errors.New("caller gave up")
	releases := map[string]release{
		"close":      func(s *Session[r119Part], _ context.CancelCauseFunc) { _ = s.Close() },
		"ctx-cancel": func(_ *Session[r119Part], c context.CancelCauseFunc) { c(nil) },
		"ctx-cause":  func(_ *Session[r119Part], c context.CancelCauseFunc) { c(cause) },
	}
	cells := 0
	for name, rel := range releases {
		for _, late := range []bool{false, true} {
			for _, bodyEnds := range []string{"clean", "fault"} {
				cells++
				parent, cancelParent := context.WithCancelCause(context.Background())
				s := NewSession[r119Part](parent)
				blocked := make(chan struct{})
				unblock := make(chan struct{})
				s.Go("run", func() {
					defer s.CloseParts()
					defer s.CancelContext()
					defer func() { close(blocked); <-unblock }() // the source's Cancel
					if bodyEnds == "fault" {
						panic("run fault")
					}
				})
				<-blocked
				res := make(chan error, 1)
				next := func() { _, err := s.Next(); res <- err }
				if !late {
					go next()
					runtime.Gosched()
				}
				r119within(t, name+": Err", func() { _ = s.Err() })
				rel(s, cancelParent)
				if late {
					r119within(t, name+": Next", next)
				}
				var err error
				select {
				case err = <-res:
				case <-time.After(20 * time.Second):
					t.Fatalf("HANG: %s late=%v %s: Next is not released", name, late, bodyEnds)
				}
				if err == nil || errors.Is(err, io.EOF) {
					t.Fatalf("%s late=%v %s: Next = %v, want a non-EOF error", name, late, bodyEnds, err)
				}
				if name == "ctx-cause" && bodyEnds == "clean" && !errors.Is(err, cause) {
					t.Fatalf("%s: Next = %v, want the cause", name, err)
				}
				r119within(t, name+": Close", func() { _ = s.Close() })
				close(unblock)
				cancelParent(nil)
			}
		}
	}
	t.Logf("%d cells", cells)
}
