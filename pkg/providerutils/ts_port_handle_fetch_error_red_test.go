//go:build tsportred

package providerutils_test

import (
	"errors"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// Red port (finding, awaiting a ruling): internalhttp.TransportError, the Go
// handleFetchError, wraps an error that is not a network failure as a
// retryable "Cannot connect to API" error where TS returns it as is.

// TS case (red, no directive until fixed): packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > unknown errors > should return unknown errors as-is
// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > unknown errors > should return unknown errors as-is
func TestTSPortHandleFetchErrorReturnsUnknownErrorsAsIs(t *testing.T) {
	unknown := errors.New("Something unexpected")
	if got := internalhttp.TransportError(unknown); got != unknown {
		t.Fatalf("got %#v, want the unknown error as is", got)
	}
}
