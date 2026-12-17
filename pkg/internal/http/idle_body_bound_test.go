package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// Both shared transports bound an idle response body at 300 s (Node's fetch,
// undici bodyTimeout); a caller's own client is used as is.
func TestSharedTransportsBoundIdleBodies(t *testing.T) {
	cases := []struct {
		name   string
		client *http.Client
	}{
		{"DefaultHTTPClient", DefaultHTTPClient},
		{"Config.Timeout client", NewClient(Config{Timeout: time.Minute}).client},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, ok := tc.client.Transport.(*fileutil.IdleBodyTransport)
			if !ok {
				t.Fatalf("transport = %T, want *fileutil.IdleBodyTransport", tc.client.Transport)
			}
			if tr.Idle != 300*time.Second {
				t.Fatalf("Idle = %v, want 300s", tr.Idle)
			}
			if _, ok := tr.Base.(*http.Transport); !ok {
				t.Fatalf("Base = %T, want the shared *http.Transport", tr.Base)
			}
		})
	}
	caller := &http.Client{Transport: successBodyRoundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("unused") })}
	if got := NewClient(Config{HTTPClient: caller}).client; got != caller {
		t.Fatal("the caller's client was replaced")
	}
}

// The idle timeout of a stream body is a network failure, as undici's
// UND_ERR_BODY_TIMEOUT is in TS handleFetchError: the retryable "Failed to
// process successful response", never an abort, and the timeout stays
// reachable.
func TestStreamBodyIdleTimeoutIsRetryableSuccessfulResponseFailure(t *testing.T) {
	idle := &fileutil.BodyIdleTimeoutError{Idle: 300 * time.Second}
	body := &successBodyFailingReader{data: []byte("data: one\n\n"), err: idle}
	c := successBodyStubClient(body)
	resp, err := c.DoStream(context.Background(), Request{Method: http.MethodGet, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	if string(b) != "data: one\n\n" {
		t.Fatalf("body = %q", b)
	}
	if pe := wantSuccessfulResponseFailure(t, err, true); pe.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", pe.StatusCode)
	}
	var got *fileutil.BodyIdleTimeoutError
	if !errors.As(err, &got) || got != idle {
		t.Fatalf("the idle timeout is not reachable: %v", err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v reads as the caller's cancel or deadline", err)
	}
	if !IsConnectionFailure(idle) {
		t.Fatal("IsConnectionFailure(BodyIdleTimeoutError) = false")
	}
}
