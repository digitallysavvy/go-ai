package policy

import (
	"context"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// Round 120 closeout: the HTTP policy client closes the response of the caller's
// http.Client with a guarded call after the read, not with a defer. A Close that
// panics is dropped (as its error was), the answer stands; a Close that ends the
// goroutine ends only the evaluation goroutine, whose done reports the fault.
type r120coBody struct {
	io.Reader
	fire func()
}

func (b r120coBody) Close() error { b.fire(); return nil }

type r120coRoundTripper struct{ fire func() }

func (rt r120coRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: r120coBody{strings.NewReader(`{"result":true}`), rt.fire}}, nil
}

func TestR120closeoutHTTPClientBodyCloseFault(t *testing.T) {
	c := HTTPPolicyClient("http://opa.test", HTTPClientOptions{Client: &http.Client{Transport: r120coRoundTripper{func() { panic("close boom") }}}})
	got := make(chan any, 1)
	go func() {
		res, err := c.Evaluate(context.Background(), "p", map[string]any{})
		if err != nil {
			got <- err
			return
		}
		got <- res
	}()
	select {
	case r := <-got:
		if r != true {
			t.Fatalf("a Close that panics changed the answer: %v", r)
		}
	case <-time.After(60 * time.Second): // failure net only
		t.Fatal("HANG")
	}

	// A Goexit in Close ends the goroutine that runs it, which is the guard.Go
	// goroutine of the evaluation: the fault is its.
	c = HTTPPolicyClient("http://opa.test", HTTPClientOptions{Client: &http.Client{Transport: r120coRoundTripper{func() { runtime.Goexit() }}}})
	faulted := make(chan *guard.Fault, 1)
	guard.Go("r120 closeout cell", func() { _, _ = c.Evaluate(context.Background(), "p", map[string]any{}) }, func(f *guard.Fault) { faulted <- f })
	select {
	case f := <-faulted:
		if f == nil || f.Kind != guard.Goexit {
			t.Fatalf("fault = %v, want the Goexit reported by the rooting guard.Go", f)
		}
	case <-time.After(60 * time.Second): // failure net only
		t.Fatal("HANG")
	}
}
