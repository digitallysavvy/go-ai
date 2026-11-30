// Package streamcontract is the shared Close / Next / cancel contract for every
// stream implementer listed in pkg/internal/registrylint/streams.tsv (work item
// W10 of the Oct-27 regression test plan).
//
// The contract comes from the provider.TextStream documentation: Close is safe
// to call more than once, Close releases a Next that is blocked waiting for data,
// Next after Close returns an error (the documented value is io.EOF), and Close
// racing with Next is not a data race. Each package that owns stream types has a
// streamcontract_test.go with TestStreamCloseContract; it builds one Subject per
// type and calls Run. A type that cannot be built through its constructors has a
// named skip, never a missing row.
//
// Reproduce one type:
//
//	go test -race -run 'StreamCloseContract/<type>' ./pkg/<dir>/
//
// Rounds: the concurrent cases repeat Rounds() times (20 by default, 50 with
// STREAMCONTRACT_N=50, the CI setting).
package streamcontract

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// safetyNet bounds every wait. It is a generous hang detector, never an
// assertion about speed.
const safetyNet = 10 * time.Second

// settle is how long closeReleasesNext waits for a Next on a fresh stream to
// fail on its own before it calls Close. Only an early error is acted on, so a
// slow machine cannot fail a healthy stream.
const settle = 50 * time.Millisecond

// hung records the types where a case already hung, so the remaining cases of
// that type are skipped instead of each waiting out the safety net again.
var hung sync.Map

// Subject is one fresh instance of a stream type, seen through closures so the
// element type does not matter.
type Subject struct {
	// Next pulls one element. It returns nil when it got an element and the
	// stream's error (io.EOF at the end) otherwise. It must not touch the
	// stream beyond the type's own Next.
	Next func() error
	// Close is the type's Close.
	Close func() error
	// Err is the type's Err; nil when the type has none.
	Err func() error
	// Release frees whatever feeds the stream (closes a pipe, cancels a
	// context). It is called at cleanup so a failing case leaks nothing. May be
	// nil.
	Release func()
	// Finite is true when the source ends by itself (a slice, a closed
	// channel). Next never blocks forever there; the blocked-Next case is
	// skipped and the racing case runs against the finite source instead.
	Finite bool
}

// Maker builds one fresh Subject. It is called once per case.
type Maker func(t *testing.T) Subject

// Rounds returns how many times the racing cases repeat.
func Rounds() int {
	if v, err := strconv.Atoi(os.Getenv("STREAMCONTRACT_N")); err == nil && v > 0 {
		return v
	}
	return 20
}

// Case names, as they appear in test output and in KnownDefect.
const (
	CaseCloseTwice        = "CloseTwice"
	CaseNextAfterClose    = "NextAfterCloseErrors"
	CaseCloseInsideLoop   = "CloseInsideLoop"
	CaseCloseReleasesNext = "CloseReleasesBlockedNext"
	CaseConcurrent        = "ConcurrentCloseAndNext"
)

// Option adjusts Run.
type Option func(map[string]string)

// KnownDefect skips one case with a reason that names the defect id in
// state/parity/oct_27_2026/reports/cr-th-J.md. The case must be listed there;
// remove the option when the defect is fixed.
func KnownDefect(caseName, reason string) Option {
	return func(m map[string]string) { m[caseName] = reason }
}

// Run runs the contract for the type named name as subtests of t.
func Run(t *testing.T, name string, mk Maker, opts ...Option) {
	t.Helper()
	known := map[string]string{}
	for _, o := range opts {
		o(known)
	}
	cases := []struct {
		name string
		fn   func(*testing.T, string, Maker)
	}{
		{CaseCloseTwice, closeTwice},
		{CaseNextAfterClose, nextAfterClose},
		{CaseCloseInsideLoop, closeInsideLoop},
		{CaseCloseReleasesNext, closeReleasesNext},
		{CaseConcurrent, concurrent},
	}
	t.Run(name, func(t *testing.T) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				if why, ok := known[c.name]; ok {
					t.Skip("known defect: " + why)
				}
				if _, ok := hung.Load(name); ok {
					t.Skip("an earlier case of " + name + " hung")
				}
				c.fn(t, name, mk)
			})
		}
	})
}

// built calls the Maker and fails the case when the Subject cannot be driven.
func built(t *testing.T, mk Maker) Subject {
	t.Helper()
	s := mk(t)
	if s.Next == nil || s.Close == nil {
		t.Fatalf("the Maker built a Subject with Next set: %v, Close set: %v; both are required, or no case would touch the stream", s.Next != nil, s.Close != nil)
	}
	return s
}

func fresh(t *testing.T, mk Maker) Subject {
	t.Helper()
	s := built(t, mk)
	t.Cleanup(func() { release(s) })
	return s
}

func within(t *testing.T, name, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(safetyNet):
		hung.Store(name, true)
		t.Fatalf("%s: %s did not return within %v (hang; reproduce: go test -race -run 'StreamCloseContract/%s')", name, what, safetyNet, name)
	}
}

func closeTwice(t *testing.T, name string, mk Maker) {
	s := fresh(t, mk)
	within(t, name, "Close x3", func() {
		for i := 0; i < 3; i++ {
			_ = s.Close()
		}
	})
}

func nextAfterClose(t *testing.T, name string, mk Maker) {
	s := fresh(t, mk)
	within(t, name, "Close then Next", func() {
		_ = s.Close()
		err := s.Next()
		if err == nil {
			t.Errorf("%s: Next after Close returned an element with a nil error, want an error (the documented value is io.EOF)", name)
			return
		}
		if !errors.Is(err, io.EOF) {
			t.Logf("%s: Next after Close returned %v, the TextStream contract documents io.EOF", name, err)
		}
	})
}

// closeInsideLoop is the in-loop cancel: a consumer that calls Close from
// inside its loop must see the loop end, never an element after Close and never
// a cancel error from Err.
func closeInsideLoop(t *testing.T, name string, mk Maker) {
	s := fresh(t, mk)
	within(t, name, "Close from inside the Next loop", func() {
		if s.Finite {
			_ = s.Next() // a finite source may be empty; the result is not asserted
		}
		_ = s.Close()
		if err := s.Next(); err == nil {
			t.Errorf("%s: Next after an in-loop Close returned an element, want an error", name)
		}
		if s.Err != nil {
			if err := s.Err(); errors.Is(err, errCanceled) {
				t.Errorf("%s: Err after an in-loop Close reports the cancel: %v", name, err)
			}
		}
	})
}

func closeReleasesNext(t *testing.T, name string, mk Maker) {
	s := fresh(t, mk)
	if s.Finite {
		t.Skip("finite source: Next never blocks")
	}
	started := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		close(started)
		ended <- s.Next()
	}()
	<-started
	// The case proves nothing for a subject whose Next fails before Close is
	// called (a stream built dead: nil body, failed constructor): every
	// contract case would pass against it. A Next that has not returned after
	// the settle wait, or returned an element, is a live idle stream.
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("%s: Next returned %v before Close was called; the subject is not a live idle stream, so the contract was not exercised", name, err)
		}
		ended <- nil
	case <-time.After(settle):
	}
	within(t, name, "Close", func() { _ = s.Close() })
	select {
	case <-ended:
	case <-time.After(safetyNet):
		hung.Store(name, true)
		t.Fatalf("%s: Close did not release a blocked Next within %v (reproduce: go test -race -run 'StreamCloseContract/%s')", name, safetyNet, name)
	}
}

func concurrent(t *testing.T, name string, mk Maker) {
	for i := 0; i < Rounds(); i++ {
		s := built(t, mk)
		var wg sync.WaitGroup
		nexts := make(chan struct{})
		wg.Add(3)
		go func() {
			defer wg.Done()
			close(nexts)
			for j := 0; j < 10000; j++ {
				if s.Next() != nil {
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			<-nexts
			_ = s.Close()
		}()
		go func() {
			defer wg.Done()
			<-nexts
			_ = s.Close()
		}()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(safetyNet):
			release(s)
			hung.Store(name, true)
			t.Fatalf("%s: Close racing with Next hung (round %d; reproduce: go test -race -run 'StreamCloseContract/%s')", name, i, name)
		}
		release(s)
	}
}

// release runs s.Release with the safety net: a Release that hangs (it closes
// a stream whose Close is the defect under test) must not hang the test binary.
func release(s Subject) {
	if s.Release == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Release()
	}()
	select {
	case <-done:
	case <-time.After(safetyNet):
	}
}

var errCanceled = context.Canceled

// PipeBody returns a response body that blocks every Read until data is
// written or the body is closed, and release (an idempotent writer-side close).
// It stands in for an HTTP response body whose server went quiet.
func PipeBody() (body io.ReadCloser, write func(string), release func()) {
	pr, pw := io.Pipe()
	return pr, func(s string) { _, _ = pw.Write([]byte(s)) }, func() { _ = pw.Close(); _ = pr.Close() }
}
