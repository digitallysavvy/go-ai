package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/provider-utils/src/cancel-response-body.test.ts :: cancelResponseBody > should cancel the body to release the connection
func TestCodexPutilsCloseResponseBody(t *testing.T) {
	body := &codexPutilsResponseBody{Reader: strings.NewReader("\x01\x02\x03")}
	client := ut1Client(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	})
	if _, err := client.Do(t.Context(), Request{Method: http.MethodGet, Path: "/"}); err != nil {
		t.Fatal(err)
	}
	if body.calls != 1 {
		t.Fatalf("body Close called %d times, want once", body.calls)
	}
}

// TS: packages/provider-utils/src/cancel-response-body.test.ts :: cancelResponseBody > should be a no-op when the body is null
func TestCodexPutilsCloseAbsentResponseBody(t *testing.T) {
	client := ut1Client(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNoContent}, nil
	})
	if _, err := client.Do(t.Context(), Request{Method: http.MethodGet, Path: "/"}); err != nil {
		t.Fatalf("closing a response with no body: %v", err)
	}
}

// TS: packages/provider-utils/src/cancel-response-body.test.ts :: cancelResponseBody > should swallow cancel errors so the original rejection is preserved
func TestCodexPutilsIgnoreResponseBodyCloseError(t *testing.T) {
	body := &codexPutilsResponseBody{Reader: strings.NewReader("bad request"), err: errors.New("cannot cancel")}
	client := ut1Client(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request", Body: body}, nil
	})
	var result any
	err := client.DoJSON(t.Context(), Request{Method: http.MethodGet, Path: "/"}, &result)
	var status *HTTPStatusError
	if !errors.As(err, &status) || status.StatusCode != 400 || status.StatusText != "Bad Request" || string(status.Body) != "bad request" || errors.Is(err, body.err) {
		t.Fatalf("error = %v; want the original HTTP error without the close failure", err)
	}
	if body.calls != 1 {
		t.Fatalf("body Close called %d times, want once", body.calls)
	}
}

type codexPutilsResponseBody struct {
	io.Reader
	err   error
	calls int
}

func (b *codexPutilsResponseBody) Close() error {
	b.calls++
	return b.err
}

// Mirrors the refused-loopback case with an in-memory transport.
func TestCodexPutilsMultipartFetchRejectionReleasesSource(t *testing.T) {
	input, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	source := &closeTrackingReader{PipeReader: input, closed: make(chan struct{})}
	body, contentType, err := NewMultipartStreamBody([]MultipartStreamPart{
		{Name: "purpose", Value: "batch"},
		{IsFile: true, Name: "file", Filename: "batch.jsonl", Content: source},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = body.Close() })
	client := NewClient(Config{BaseURL: "https://api.test.com", HTTPClient: &http.Client{Transport: ut1RoundTripper(func(req *http.Request) (*http.Response, error) {
		// The RoundTripper contract requires closing the request body, including on failure.
		_ = req.Body.Close()
		return nil, errors.New("fetch failed")
	})}})
	var out map[string]any
	err = client.DoJSON(t.Context(), Request{Method: http.MethodPost, Path: "/files", Headers: map[string]string{"Content-Type": contentType}, Body: body}, &out)
	if err == nil {
		t.Fatal("request succeeded; want a fetch rejection")
	}
	ut1WaitClosed(t, source.closed)
}

// TS: packages/provider-utils/src/is-abort-error.test.ts :: isAbortError > returns false for unrelated errors
func TestCodexPutilsUnrelatedErrorIsNotAnAbort(t *testing.T) {
	if isCallerAbort(errors.New("some unrelated failure"), nil) {
		t.Fatal("an unrelated error was classified as an abort")
	}
}

// TS: packages/provider-utils/src/parse-json.test.ts :: parseJSON > should throw JSONParseError for invalid JSON
func TestCodexPutilsInvalidJSONError(t *testing.T) {
	client := ut1Client(func(*http.Request) (*http.Response, error) {
		return ut1JSONResponse(http.StatusOK, "OK", "invalid json"), nil
	})
	var got any
	err := client.DoJSON(context.Background(), Request{Method: http.MethodGet, Path: "/"}, &got)
	var parseErr *providererrors.JSONParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("error = %v (%T), want JSONParseError", err, err)
	}
}
