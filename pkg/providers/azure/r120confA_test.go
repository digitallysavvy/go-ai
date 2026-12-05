package azure

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r120confAReadPanicBody struct{ closed *atomic.Int32 }

func (b r120confAReadPanicBody) Read([]byte) (int, error) { panic("read boom") }
func (b r120confAReadPanicBody) Close() error             { b.closed.Add(1); return nil }

type r120confART struct{ closed *atomic.Int32 }

func (rt r120confART) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: r120confAReadPanicBody{rt.closed}}, nil
}

// confA: a body whose Read panics is still closed by the MAI image call.
func TestR120confAMaiImageBodyClosedWhenReadPanics(t *testing.T) {
	var closed atomic.Int32
	m := &azureMaiImageModel{
		url:        func(string) (string, error) { return "http://azure.test/x", nil },
		httpClient: &http.Client{Transport: r120confART{&closed}},
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = m.call(context.Background(), nil, nil, providerutils.OrderedMap{}, nil, nil)
	}()
	if closed.Load() != 1 {
		t.Fatalf("Body.Close calls = %d after a Read that panicked, want 1", closed.Load())
	}
}
