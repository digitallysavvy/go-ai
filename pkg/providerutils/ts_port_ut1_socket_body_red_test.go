//go:build tsportred

package providerutils_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"syscall"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// ut1SocketBody yields a partial JSON body and then fails with err, as a TS
// ReadableStream that enqueues '{"value":' and then errors.
type ut1SocketBody struct {
	sent bool
	err  error
}

func (b *ut1SocketBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, `{"value":`), nil
	}
	return 0, b.err
}

func (b *ut1SocketBody) Close() error { return nil }

// ut1SocketError is TS UND_ERR_SOCKET 'other side closed' under a
// TypeError('terminated'): the connection reset a Go body read reports.
func ut1SocketError() error {
	return &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
}

func ut1SocketResponse(err error) *http.Response {
	return &http.Response{
		StatusCode: 200, Status: "200 OK", ContentLength: -1,
		Header: http.Header{"X-Request-Id": {"request-id"}},
		Body:   &ut1SocketBody{err: err},
	}
}

func ut1WantRetryableSuccessFailure(t *testing.T, err error, cause error) {
	t.Helper()
	perr := providererrors.NewProviderError("test", 0, "", "", err)
	if perr.Message != providererrors.FailedToProcessSuccessfulResponseMessage || perr.StatusCode != 200 {
		t.Fatalf("provider error = %+v, want %q with status 200", perr, providererrors.FailedToProcessSuccessfulResponseMessage)
	}
	if got := perr.ResponseHeaders["x-request-id"]; got != "request-id" {
		t.Fatalf("response headers = %v, want x-request-id: request-id", perr.ResponseHeaders)
	}
	if !errors.Is(err, cause) {
		t.Fatalf("err = %v, want the socket error in its chain", err)
	}
	if !perr.IsRetryable() {
		t.Fatalf("provider error %+v is not retryable, want retryable", perr)
	}
}

// Red port (finding): Client.Do reports a body read that fails with a socket
// error as a *providererrors.DownloadError ("Failed to download ...") that is
// not retryable and carries no status or headers; TS gives the APICallError
// "Failed to process successful response" with status 200, the response
// headers and isRetryable true. Fix: pkg/internal/http/client.go Do, where
// fileutil.ReadResponseWithSizeLimit fails with a non-size-limit error, should
// return SuccessfulResponseFailure(httpResp, err), retryable when the cause is
// a network error (ECONNRESET, unexpected EOF, closed connection).

// TS case (red, no directive until fixed): packages/provider-utils/src/post-to-api.test.ts :: postJsonToApi > should mark socket errors while reading successful response bodies as retryable
func TestTSPortUT1PostJSONSocketErrorWhileReadingBodyIsRetryable(t *testing.T) {
	cause := ut1SocketError()
	client := internalhttp.NewClient(internalhttp.Config{BaseURL: "https://api.example.com", HTTPClient: &http.Client{Transport: tsPortRHTransport(func(*http.Request) (*http.Response, error) {
		return ut1SocketResponse(cause), nil
	})}})
	var out struct {
		Value string `json:"value"`
	}
	err := client.DoJSON(context.Background(), internalhttp.Request{Method: http.MethodPost, Path: "/v1/generate", Body: map[string]any{"prompt": "test"}}, &out)
	if err == nil {
		t.Fatal("err = nil, want a retryable Failed to process successful response error")
	}
	ut1WantRetryableSuccessFailure(t, err, cause)
}
