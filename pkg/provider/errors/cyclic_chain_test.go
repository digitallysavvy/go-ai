package errors

import (
	"testing"
	"time"
)

type selfWrapErr struct{}

func (e *selfWrapErr) Error() string { return "self" }
func (e *selfWrapErr) Unwrap() error { return e }

type cycNode struct{ next error }

func (e *cycNode) Error() string { return "node" }
func (e *cycNode) Unwrap() error { return e.next }

func cyclicChains() map[string]error {
	a, b := &cycNode{}, &cycNode{}
	a.next, b.next = b, a
	return map[string]error{"self-wrapping": &selfWrapErr{}, "two-node cycle": a}
}

// within fails the test when f does not return in time (an unbounded error
// walk never returns on a cyclic chain).
func within(t *testing.T, name string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return on a cyclic error chain", name)
	}
}

// Error classification reads caller-supplied error chains only through the
// bounded walk: a cyclic chain is answered (no match) and a match below the
// cycle's reach is still found.
func TestErrorChainsThatCycleAreClassifiedWithoutHanging(t *testing.T) {
	t.Parallel()
	for name, cyc := range cyclicChains() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			within(t, name, func() {
				if IsLoadAPIKeyError(cyc) || IsProviderError(cyc) || IsRateLimitError(cyc) {
					t.Errorf("a cyclic chain without a matching error matched")
				}
				pe := NewProviderError("p", 500, "", "boom", cyc)
				if pe == nil || !IsProviderError(pe) {
					t.Errorf("NewProviderError with a cyclic cause did not return a ProviderError")
				}
				_ = pe.IsRetryable
			})
		})
	}
	t.Run("match before the cycle is found", func(t *testing.T) {
		t.Parallel()
		for name, cyc := range cyclicChains() {
			wrapped := &cycNode{next: NewLoadAPIKeyError("X", "X_KEY")}
			_ = name
			within(t, name, func() {
				if !IsLoadAPIKeyError(wrapped) {
					t.Errorf("LoadAPIKeyError below a wrapper not found")
				}
				outer := NewProviderError("p", 429, "", "x", cyc)
				if !IsProviderError(outer) {
					t.Errorf("provider error not found")
				}
			})
		}
	})
}
