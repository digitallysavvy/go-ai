package providerutils_test

import (
	"errors"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// Was red until ruling 39 (v0.6.0): internalhttp.TransportError, the Go
// handleFetchError, returns an error that is not a network failure as is,
// not retryable, as TS.

// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > unknown errors > should return unknown errors as-is
func TestTSPortHandleFetchErrorReturnsUnknownErrorsAsIs(t *testing.T) {
	unknown := errors.New("Something unexpected")
	got := internalhttp.TransportError(unknown)
	if got != unknown {
		t.Fatalf("got %#v, want the unknown error as is", got)
	}
	if r, ok := got.(interface{ IsRetryable() bool }); ok && r.IsRetryable() {
		t.Fatal("the unknown error is retryable")
	}
}
