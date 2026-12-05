package policy

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
)

// confA: a caller body whose Read panics must still be closed (the old defer
// closed it while the panic unwound; the guarded call after the read is skipped
// by the panic).
type r120confAReadPanicBody struct{ closed *atomic.Int32 }

func (b r120confAReadPanicBody) Read([]byte) (int, error) { panic("read boom") }
func (b r120confAReadPanicBody) Close() error             { b.closed.Add(1); return nil }

type r120confAReadPanicRT struct{ closed *atomic.Int32 }

func (rt r120confAReadPanicRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: r120confAReadPanicBody{rt.closed}}, nil
}

func TestR120confAPolicyBodyClosedWhenReadPanics(t *testing.T) {
	var closed atomic.Int32
	c := HTTPPolicyClient("http://opa.test", HTTPClientOptions{Client: &http.Client{Transport: r120confAReadPanicRT{&closed}}})
	func() {
		defer func() { _ = recover() }()
		_, _ = c.Evaluate(context.Background(), "p", map[string]any{})
	}()
	if closed.Load() != 1 {
		t.Fatalf("Body.Close calls = %d after a Read that panicked, want 1 (connection leak)", closed.Load())
	}
}
