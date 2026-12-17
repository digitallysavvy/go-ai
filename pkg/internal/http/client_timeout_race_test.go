package http

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// net/http marks its own Client.Timeout in the error text only when its timer
// goroutine ran before the transport returned. The request context it derives
// from the same Timeout can end the request first; the error is then a plain
// "context deadline exceeded". The classification must not depend on that
// order: once the request has run for the client's Timeout, a deadline is the
// client's timeout (returned unchanged, TS TimeoutError), never "Cannot connect".
func TestClientTimeoutWithoutTheNetHTTPMarkStaysAnAbort(t *testing.T) {
	hc := &http.Client{Timeout: 50 * time.Millisecond}
	unmarked := &url.Error{Op: "Get", URL: "http://127.0.0.1/x", Err: context.DeadlineExceeded}

	got := transportErrorForRequest(context.Background(), unmarked, hc, time.Now().Add(-time.Second))
	if got != error(unmarked) {
		t.Fatalf("unmarked Client.Timeout = %v (%T), want the error unchanged", got, got)
	}
	if _, ok := NoResponseError(got); !ok {
		t.Fatal("NoResponseError(unmarked Client.Timeout) = false")
	}

	// before the client's Timeout has passed the deadline is not the client's:
	// it is the transport's own timeout, which TS retries
	got = transportErrorForRequest(context.Background(), unmarked, hc, time.Now())
	if got == nil || !strings.HasPrefix(got.Error(), "Cannot connect to API: ") {
		t.Fatalf("deadline before the client Timeout = %v, want Cannot connect to API", got)
	}

	// a client without a Timeout: unchanged rule
	got = transportErrorForRequest(context.Background(), unmarked, &http.Client{}, time.Now().Add(-time.Second))
	if got == nil || !strings.HasPrefix(got.Error(), "Cannot connect to API: ") {
		t.Fatalf("no client Timeout = %v, want Cannot connect to API", got)
	}
}

// The real client, many times with a short Timeout: whichever of net/http's
// timer and the request context ends the request, the result is the caller's
// timeout.
func TestClientTimeoutIsAnAbortEveryTime(t *testing.T) {
	srv := r92carryHangingServer(t)
	c := NewClient(Config{BaseURL: srv.URL, Timeout: 2 * time.Millisecond})
	for i := 0; i < 200; i++ {
		_, err := c.Do(context.Background(), Request{Method: http.MethodGet, Path: "/x"})
		if err == nil || strings.HasPrefix(err.Error(), "Cannot connect") || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("run %d: Client.Timeout = %v, want it unchanged", i, err)
		}
	}
}
