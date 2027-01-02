//go:build tsportred

package openai

import (
	"errors"
	"testing"
)

// Finding, not credited (ruling 39, owner platform): TS doCreateWebRTCSession
// rejects with the very error a failing fetch rejects with
// (openai-realtime-model-live.test.ts "preserves abort errors",
// rejects.toBe(error)). Go's shared client wraps an error returned by the
// caller's RoundTripper as the retryable "Cannot connect to API" connect
// error (pkg/internal/http/client.go, unknown-error mapping), so the caller
// gets a different value. The Go abort signal (a cancelled context) is
// covered by TestTSPortLiveWebRTCPreservesAbortErrors. Run with
// -tags tsportred.
func TestTSPortRedLiveWebRTCTransportErrorAsIs(t *testing.T) {
	aborted := errors.New("AbortError: Aborted")
	fetch := &liveWebRTCFetch{err: aborted}
	_, err := liveWebRTCModel(t, Config{APIKey: "test-key", HTTPClient: fetch.client()}).DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{SDP: "offer"})
	if err != aborted { //nolint:errorlint // TS rejects.toBe(error): the same error value
		t.Fatalf("err = %v (%T), want the transport's error itself", err, err)
	}
}
