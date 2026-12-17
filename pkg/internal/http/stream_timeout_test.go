package http

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// TestDoStreamIgnoresDefaultClientTimeout: the shared default client's
// whole-request timeout must not cut off a stream that is still flowing.
func TestDoStreamIgnoresDefaultClientTimeout(t *testing.T) {
	orig := DefaultHTTPClient
	DefaultHTTPClient = &http.Client{Timeout: 100 * time.Millisecond}
	defer func() { DefaultHTTPClient = orig }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		for i := 0; i < 4; i++ {
			_, _ = w.Write([]byte("data: x\n\n"))
			fl.Flush()
			time.Sleep(80 * time.Millisecond)
		}
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL})
	resp, err := c.DoStream(context.Background(), Request{Method: http.MethodGet, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("stream cut off: %v", err)
	}
	if len(b) != 4*len("data: x\n\n") {
		t.Fatalf("got %d bytes", len(b))
	}
}

func TestStatusProviderError(t *testing.T) {
	err := StatusProviderError("x", 503, http.Header{"Retry-After": {"1"}}, []byte(`{"message":"busy"}`))
	pe, ok := err.(interface{ IsRetryable() bool })
	if !ok || !pe.IsRetryable() {
		t.Fatalf("503 should be retryable: %v", err)
	}
	if got := StatusProviderError("x", 400, nil, []byte(`oops`)); got.(interface{ IsRetryable() bool }).IsRetryable() {
		t.Fatal("400 must not be retryable")
	}
}

// A slow non-streaming provider call (reasoning model, image generation) must
// not hit an arbitrary whole-request timeout: TS fetch has none.
func TestDefaultHTTPClientHasNoWholeRequestTimeout(t *testing.T) {
	if DefaultHTTPClient.Timeout != 0 {
		t.Fatalf("DefaultHTTPClient.Timeout = %v, want 0", DefaultHTTPClient.Timeout)
	}
	idle, _ := DefaultHTTPClient.Transport.(*fileutil.IdleBodyTransport)
	var tr *http.Transport
	ok := idle != nil
	if ok {
		tr, ok = idle.Base.(*http.Transport)
	}
	if !ok || tr.ResponseHeaderTimeout != 5*time.Minute {
		t.Fatalf("transport = %#v, want a 5 minute response header timeout", DefaultHTTPClient.Transport)
	}
}
