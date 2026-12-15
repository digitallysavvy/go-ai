package fx

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Go has one *http.Request where the TS case layers a fetch init over a
// Request or URL input, so both TS input types collapse to the caller's
// request carrying the init's method, body, headers and context. Browser
// fetch fields (credentials) have no net/http counterpart.
// TS: packages/harness-fx/src/fx-transport.test.ts :: fx Gateway transport > preserves init overrides for passthrough %s input
func TestTSFxTransportPassthroughKeepsCallerValues(t *testing.T) {
	h := &transportHarness{turn: newTurnState()}
	var forwarded *http.Request
	var forwardedBody string
	o := h.options(func(req *http.Request) (*http.Response, error) {
		forwarded = req
		b, _ := io.ReadAll(req.Body)
		forwardedBody = string(b)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})
	o.baseURL = "https://gateway.example"
	o.headers = map[string]string{"x-client-app": "adapter"}
	tr := newTransport(o)
	defer tr.stop()
	overrideCtx, cancelOverride := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(overrideCtx, http.MethodPut, "https://other.example/resource", strings.NewReader("override"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-override", "override")
	req.Header.Set("x-client-app", "caller")
	if _, err := readAll(t, tr, req); err != nil {
		t.Fatal(err)
	}
	if forwarded.URL.String() != "https://other.example/resource" || forwarded.Method != http.MethodPut || forwardedBody != "override" {
		t.Errorf("forwarded %s %s %q", forwarded.Method, forwarded.URL, forwardedBody)
	}
	if forwarded.Header.Get("x-client-app") != "caller" || forwarded.Header.Get("x-override") != "override" {
		t.Errorf("headers = %v", forwarded.Header)
	}
	if forwarded.Context().Err() != nil {
		t.Error("the forwarded request was aborted early")
	}
	cancelOverride()
	if forwarded.Context().Err() == nil {
		t.Error("the override signal did not reach the forwarded request")
	}
}
