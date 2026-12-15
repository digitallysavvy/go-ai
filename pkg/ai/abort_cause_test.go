package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Chain shapes for the "was this caused by an abort" decision (TS
// isCausedByAbort reads the error and at most four causes below it). Every
// public entry point that decides this from an error that can come from caller
// code is run on each shape under a watchdog: a self-referential or
// mutually-referential Unwrap chain, or a joined tree with a cycle, must not
// hang it.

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

func abortCauseWrap(err error, times int) error {
	for i := 0; i < times; i++ {
		err = fmt.Errorf("wrapped: %w", err)
	}
	return err
}

type abortCauseShape struct {
	name  string
	err   func() error
	abort bool // the decision wanted: caused by an abort within five levels
}

// cyclic reports a shape whose Unwrap chain contains a cycle.
func (s abortCauseShape) cyclic() bool { return strings.Contains(s.name, "cycle") }

// abortCauseShapesWhere returns the shapes with (or without) a cycle.
func abortCauseShapesWhere(cyclic bool) []abortCauseShape {
	var out []abortCauseShape
	for _, s := range abortCauseShapes() {
		if s.cyclic() == cyclic {
			out = append(out, s)
		}
	}
	return out
}

func abortCauseShapes() []abortCauseShape {
	return []abortCauseShape{
		{"bare abort", func() error { return context.Canceled }, true},
		{"bare deadline", func() error { return context.DeadlineExceeded }, true},
		{"abort wrapped 4 deep (fifth level, seen)", func() error { return abortCauseWrap(context.Canceled, 4) }, true},
		{"abort wrapped 5 deep (sixth level, not seen)", func() error { return abortCauseWrap(context.Canceled, 5) }, false},
		{"abort wrapped 6 deep", func() error { return abortCauseWrap(context.Canceled, 6) }, false},
		{"deadline wrapped 5 deep", func() error { return abortCauseWrap(context.DeadlineExceeded, 5) }, false},
		{"plain error", func() error { return errors.New("failed") }, false},
		{"self cycle", func() error { return &abortCauseSelf{msg: "failed"} }, false},
		{"two-node cycle", func() error {
			a := &abortCauseNode{msg: "a"}
			b := &abortCauseNode{msg: "b", next: a}
			a.next = b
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
		{"joined abort", func() error { return errors.Join(errors.New("x"), context.Canceled) }, true},
		{"cycle that wraps an abort at the end of a two-node loop", func() error {
			a := &abortCauseNode{msg: "a"}
			b := &abortCauseNode{msg: "b", next: a}
			a.next = &abortCauseNode{msg: "mid", next: &abortCauseNode{msg: "mid2", next: b}}
			return a
		}, false},
	}
}

// withWatchdog runs fn and fails the test when it has not returned in time.
func abortCauseWatchdog(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not return (an Unwrap walk without a bound?)", what)
	}
}

func TestIsCausedByAbortShapes(t *testing.T) {
	for _, tc := range abortCauseShapes() {
		t.Run(tc.name, func(t *testing.T) {
			var got bool
			abortCauseWatchdog(t, "IsCausedByAbort", func() { got = IsCausedByAbort(tc.err()) })
			if got != tc.abort {
				t.Errorf("IsCausedByAbort = %v, want %v", got, tc.abort)
			}
		})
	}
	if IsCausedByAbort(nil) {
		t.Error("IsCausedByAbort(nil) = true")
	}
}

// A custom Is method that reports an abort counts, as with errors.Is.
type abortCauseIsMethod struct{}

func (abortCauseIsMethod) Error() string        { return "custom" }
func (abortCauseIsMethod) Is(target error) bool { return target == context.DeadlineExceeded }

func TestIsCausedByAbortHonoursIsMethod(t *testing.T) {
	if !IsCausedByAbort(fmt.Errorf("wrapped: %w", abortCauseIsMethod{})) {
		t.Error("an error whose Is method matches the deadline is not seen as an abort")
	}
}

// A wide joined tree must not be walked exponentially.
func TestIsCausedByAbortWideDAG(t *testing.T) {
	leaf := errors.New("leaf")
	level := error(leaf)
	for i := 0; i < 5; i++ {
		level = &abortCauseJoin{msg: "j", children: []error{level, level, level, level, level, level, level, level}}
	}
	abortCauseWatchdog(t, "IsCausedByAbort on a wide tree", func() {
		if IsCausedByAbort(level) {
			t.Error("a tree without an abort is reported as one")
		}
	})
}

func TestAbortCauseCauseChainAs(t *testing.T) {
	timeout := &TimeoutError{Reason: TimeoutReasonTotal, Err: context.DeadlineExceeded}
	if got, ok := causeChainAs[*TimeoutError](abortCauseWrap(timeout, 4)); !ok || got != timeout {
		t.Errorf("TimeoutError at the fifth level not found: %v %v", got, ok)
	}
	// A typed lookup is not an abort decision: it reads typedCauseDepth levels.
	if _, ok := causeChainAs[*TimeoutError](abortCauseWrap(timeout, 30)); !ok {
		t.Error("TimeoutError 30 levels down not found")
	}
	if _, ok := causeChainAs[*TimeoutError](abortCauseWrap(timeout, typedCauseDepth)); ok {
		t.Error("TimeoutError beyond typedCauseDepth found")
	}
	abortCauseWatchdog(t, "causeChainAs", func() {
		if _, ok := causeChainAs[*TimeoutError](&abortCauseSelf{msg: "x"}); ok {
			t.Error("found a TimeoutError in a self cycle")
		}
	})
}

// abortCauseObserver counts the abort and error callbacks of one call.
type abortCauseObserver struct {
	mu            sync.Mutex
	aborts, fails int
}

func (o *abortCauseObserver) onAbort(context.Context, GenerateTextAbortEvent) {
	o.mu.Lock()
	o.aborts++
	o.mu.Unlock()
}

func (o *abortCauseObserver) onError(context.Context, error) {
	o.mu.Lock()
	o.fails++
	o.mu.Unlock()
}

func (o *abortCauseObserver) counts() (aborts, fails int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.aborts, o.fails
}

func TestAbortCauseGenerateText(t *testing.T) {
	abortCauseGenerateText(t, abortCauseShapesWhere(false))
}

func abortCauseGenerateText(t *testing.T, shapes []abortCauseShape) {
	zero := 0
	for _, tc := range shapes {
		t.Run(tc.name, func(t *testing.T) {
			obs := &abortCauseObserver{}
			err := tc.err()
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				return nil, err
			}}
			var gotErr error
			abortCauseWatchdog(t, "GenerateText", func() {
				_, gotErr = GenerateText(context.Background(), GenerateTextOptions{
					Model: model, Prompt: "hi", MaxRetries: &zero, OnAbortEvent: obs.onAbort,
				})
			})
			if gotErr == nil {
				t.Fatal("GenerateText did not fail")
			}
			if aborts, _ := obs.counts(); (aborts == 1) != tc.abort || aborts > 1 {
				t.Errorf("OnAbort called %d times, want %v", aborts, map[bool]int{true: 1, false: 0}[tc.abort])
			}
		})
	}
}

func TestAbortCauseStreamTextOpenError(t *testing.T) {
	abortCauseStreamTextOpenError(t, abortCauseShapesWhere(false))
}

func abortCauseStreamTextOpenError(t *testing.T, shapes []abortCauseShape) {
	zero := 0
	for _, tc := range shapes {
		t.Run(tc.name, func(t *testing.T) {
			obs := &abortCauseObserver{}
			err := tc.err()
			model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				return nil, err
			}}
			abortCauseWatchdog(t, "StreamText", func() {
				result, startErr := StreamText(context.Background(), StreamTextOptions{
					Model: model, Prompt: "hi", MaxRetries: &zero, OnAbortEvent: obs.onAbort, OnError: obs.onError,
				})
				if startErr == nil {
					_ = result.Text()
				}
			})
			aborts, fails := obs.counts()
			wantAborts, wantFails := 0, 1
			if tc.abort {
				wantAborts, wantFails = 1, 0
			}
			if aborts != wantAborts || fails != wantFails {
				t.Errorf("OnAbort = %d, OnError = %d; want %d, %d", aborts, fails, wantAborts, wantFails)
			}
		})
	}
}

// StreamText where the stream opens and then fails on read: the error comes
// from the provider stream, not from the call that opens it.
func TestAbortCauseStreamTextReadError(t *testing.T) {
	abortCauseStreamTextReadError(t, abortCauseShapesWhere(false))
}

func abortCauseStreamTextReadError(t *testing.T, shapes []abortCauseShape) {
	zero := 0
	for _, tc := range shapes {
		t.Run(tc.name, func(t *testing.T) {
			obs := &abortCauseObserver{}
			err := tc.err()
			model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				return testutil.NewMockTextStreamWithError(err), nil
			}}
			abortCauseWatchdog(t, "StreamText", func() {
				result, startErr := StreamText(context.Background(), StreamTextOptions{
					Model: model, Prompt: "hi", MaxRetries: &zero, OnAbortEvent: obs.onAbort, OnError: obs.onError,
				})
				if startErr == nil {
					_ = result.Text()
				}
			})
			aborts, fails := obs.counts()
			if tc.abort && fails != 0 {
				t.Errorf("OnError called %d times for an abort", fails)
			}
			if !tc.abort && aborts != 0 {
				t.Errorf("OnAbort called %d times for a failure", aborts)
			}
		})
	}
}

// failingTextStream returns err from Next.
type abortCauseStream struct {
	err    error
	closed bool
}

func (s *abortCauseStream) Next() (*provider.StreamChunk, error) { return nil, s.err }
func (s *abortCauseStream) Read([]byte) (int, error)             { return 0, io.EOF }
func (s *abortCauseStream) Close() error                         { s.closed = true; return nil }
func (s *abortCauseStream) Err() error                           { return s.err }

func TestAbortCauseStreamChunksEndOnEOFShapes(t *testing.T) {
	for _, tc := range abortCauseShapes() {
		t.Run(tc.name, func(t *testing.T) {
			s := &abortCauseStream{err: tc.err()}
			var yielded error
			abortCauseWatchdog(t, "StreamChunks", func() {
				for _, err := range StreamChunks(s) {
					yielded = err
				}
			})
			if yielded == nil {
				t.Error("the stream error was not yielded")
			}
			if !s.closed {
				t.Error("stream not closed")
			}
		})
	}
}

// IsGatewayCallRetryable answers false for an abort within five levels (the
// other half of its decision reads typed errors with errors.As and is not an
// abort decision: shapes without a cycle only).
func TestAbortCauseIsGatewayCallRetryable(t *testing.T) {
	for _, tc := range abortCauseShapesWhere(false) {
		t.Run(tc.name, func(t *testing.T) {
			if tc.abort && IsGatewayCallRetryable(tc.err()) {
				t.Error("an abort is reported as retryable")
			}
		})
	}
}
