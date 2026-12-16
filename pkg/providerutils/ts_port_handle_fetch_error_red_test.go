//go:build tsportred

package providerutils_test

import (
	"errors"
	"testing"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// Red ports (finding): internalhttp.TransportError, the Go handleFetchError,
// loops forever on an error whose Unwrap returns itself (errors.Is has no
// cycle check) and wraps an error that is not a network failure as a
// retryable "Cannot connect to API" error where TS returns it as is.

// tsPortCyclicError is an error whose cause is itself (TS error.cause = error).
type tsPortCyclicError struct{}

func (e *tsPortCyclicError) Error() string { return "cyclic" }
func (e *tsPortCyclicError) Unwrap() error { return e }

// TS case (red, no directive until fixed): packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > node.js fetch errors > should stop traversing cyclic error causes
func TestTSPortHandleFetchErrorStopsTraversingCyclicCauses(t *testing.T) {
	// TS asserts the cyclic error is returned as is.
	done := make(chan error, 1)
	cyc := &tsPortCyclicError{}
	go func() { done <- internalhttp.TransportError(cyc) }()
	select {
	case got := <-done:
		if got != error(cyc) {
			t.Fatalf("got %#v, want the cyclic error as is", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("TransportError did not finish on a cyclic error chain")
	}
}

// TS case (red, no directive until fixed): packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > unknown errors > should return unknown errors as-is
func TestTSPortHandleFetchErrorReturnsUnknownErrorsAsIs(t *testing.T) {
	unknown := errors.New("Something unexpected")
	if got := internalhttp.TransportError(unknown); got != unknown {
		t.Fatalf("got %#v, want the unknown error as is", got)
	}
}
