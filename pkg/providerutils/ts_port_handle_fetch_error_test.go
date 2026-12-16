package providerutils_test

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// TS handleFetchError({ error, url, requestBodyValues }) is
// internalhttp.TransportError (TransportErrorCtx with a request context): the
// error of an http.Client Do becomes the retryable "Cannot connect to API:
// <cause>" error, except the caller's own abort, which is returned unchanged.
// Go idiom for every case here: a TS APICallError with isRetryable true is an
// error that reports IsRetryable() true; a TS `toBe(error)` is an identity
// comparison. The TS url and requestBodyValues arguments have no Go parameter.

func tsPortHFEWantRetryable(t *testing.T, err error) {
	t.Helper()
	r, ok := err.(interface{ IsRetryable() bool })
	if !ok || !r.IsRetryable() {
		t.Fatalf("%T %v is not a retryable error", err, err)
	}
}

// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > abort errors > should return abort error as-is
func TestTSPortHandleFetchErrorReturnsAbortErrorAsIs(t *testing.T) {
	// TS DOMException AbortError: the nearest Go value is context.Canceled.
	abort := context.Canceled
	if got := internalhttp.TransportError(abort); got != abort {
		t.Fatalf("got %#v, want the abort error itself", got)
	}
}

// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > node.js fetch errors > should handle TypeError with "fetch failed" message
func TestTSPortHandleFetchErrorFetchFailedIsRetryable(t *testing.T) {
	// A TS TypeError('fetch failed') with a cause is an error whose text is the
	// cause's here: Go's message is "Cannot connect to API: " plus the failure's
	// own text, so the failure is the cause (TS reads its message).
	got := internalhttp.TransportError(errors.New("ECONNREFUSED"))
	tsPortHFEWantRetryable(t, got)
	if got.Error() != "Cannot connect to API: ECONNREFUSED" {
		t.Fatalf("message = %q", got.Error())
	}
}

// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > bun fetch errors > should handle ECONNRESET error
func TestTSPortHandleFetchErrorECONNRESETIsRetryable(t *testing.T) {
	cause := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	got := internalhttp.TransportError(cause)
	tsPortHFEWantRetryable(t, got)
	if !errors.Is(got, syscall.ECONNRESET) {
		t.Fatalf("the cause is lost: %v", got)
	}
}

// tsPortCyclicError is an error whose cause is itself (TS error.cause = error).
type tsPortCyclicError struct{}

func (e *tsPortCyclicError) Error() string { return "cyclic" }
func (e *tsPortCyclicError) Unwrap() error { return e }

// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > node.js fetch errors > should stop traversing cyclic error causes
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
