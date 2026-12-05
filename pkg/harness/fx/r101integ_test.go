package fx

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// A rejected model response body is recorded through the shared 2 GiB
// response limit: a declared Content-Length over it fails the fetch.
func TestR101integRejectedBodyIsBounded(t *testing.T) {
	h := &transportHarness{turn: newTurnState()}
	network := func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 500, Request: r, ContentLength: 3 << 30,
			Header: http.Header{"Content-Length": {"3221225472"}},
			Body:   io.NopCloser(strings.NewReader(`{"error":"boom"}`))}, nil
	}
	tr := newTransport(h.options(network))
	_, err := tr.fetch(modelRequest(t, `{"prompt":[]}`))
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("err = %v, want the response size limit", err)
	}
}
