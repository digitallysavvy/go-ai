package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Chain shapes for the "was this caused by an abort" decision in
// ToolLoopAgent.Generate (TS isCausedByAbort: at most five levels, and a cause
// cycle is not an abort). Each shape runs under a watchdog.

type abortCauseSelf struct{ msg string }

func (e *abortCauseSelf) Error() string { return e.msg }
func (e *abortCauseSelf) Unwrap() error { return e }

type abortCauseNode struct {
	msg  string
	next *abortCauseNode
}

func (e *abortCauseNode) Error() string { return e.msg }
func (e *abortCauseNode) Unwrap() error { return e.next }

type abortCauseJoin struct {
	msg      string
	children []error
}

func (e *abortCauseJoin) Error() string   { return e.msg }
func (e *abortCauseJoin) Unwrap() []error { return e.children }

type abortCauseShape struct {
	name  string
	err   func() error
	abort bool
}

func (s abortCauseShape) cyclic() bool { return strings.Contains(s.name, "cycle") }

func abortCauseShapes(cyclic bool) []abortCauseShape {
	all := []abortCauseShape{
		{"abort wrapped 4 deep", func() error { return tsPC15WrapAbort(context.Canceled, 4) }, true},
		{"abort wrapped 5 deep", func() error { return tsPC15WrapAbort(context.Canceled, 5) }, false},
		{"abort wrapped 6 deep", func() error { return tsPC15WrapAbort(context.Canceled, 6) }, false},
		{"deadline wrapped 4 deep", func() error { return tsPC15WrapAbort(context.DeadlineExceeded, 4) }, true},
		{"self cycle", func() error { return &abortCauseSelf{msg: "failed"} }, false},
		{"two-node cycle", func() error {
			a := &abortCauseNode{msg: "a"}
			a.next = &abortCauseNode{msg: "b", next: a}
			return a
		}, false},
		{"joined tree with a cycle", func() error {
			j := &abortCauseJoin{msg: "joined"}
			j.children = []error{j, errors.New("leaf")}
			return j
		}, false},
		{"joined tree with a cycle and an abort sibling", func() error {
			j := &abortCauseJoin{msg: "joined"}
			j.children = []error{j, context.Canceled}
			return j
		}, true},
	}
	var out []abortCauseShape
	for _, s := range all {
		if s.cyclic() == cyclic {
			out = append(out, s)
		}
	}
	return out
}

func TestAbortCauseGenerateShapes(t *testing.T) {
	abortCauseGenerate(t, append(abortCauseShapes(false), abortCauseShapes(true)...))
}

func abortCauseGenerate(t *testing.T, shapes []abortCauseShape) {
	for _, tc := range shapes {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan int, 1)
			go func() { done <- tsPC15ErrorHandlerCalls(t, tc.err()) }()
			want := 1
			if tc.abort {
				want = 0
			}
			select {
			case n := <-done:
				if n != want {
					t.Errorf("ErrorHandler called %d times, want %d", n, want)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("Generate did not return")
			}
		})
	}
}

func abortCauseNamed(names ...string) []abortCauseShape {
	var out []abortCauseShape
	for _, s := range append(abortCauseShapes(false), abortCauseShapes(true)...) {
		for _, n := range names {
			if s.name == n {
				out = append(out, s)
			}
		}
	}
	return out
}

// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return false for an abort error nested beyond the depth limit
func TestAbortCauseDepthLimit(t *testing.T) {
	shapes := abortCauseNamed("abort wrapped 5 deep", "abort wrapped 6 deep")
	if len(shapes) != 2 {
		t.Fatalf("shapes = %d, want 2", len(shapes))
	}
	abortCauseGenerate(t, shapes)
}

// TS: packages/ai/src/util/is-caused-by-abort.test.ts :: isCausedByAbort > should return false for a cause cycle
func TestAbortCauseCycle(t *testing.T) {
	shapes := abortCauseNamed("self cycle", "two-node cycle", "joined tree with a cycle")
	if len(shapes) != 3 {
		t.Fatalf("shapes = %d, want 3", len(shapes))
	}
	abortCauseGenerate(t, shapes)
}
