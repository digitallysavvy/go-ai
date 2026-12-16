package providerutils_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS response-handler.ts maps to Go as follows (Go idiom for every case here):
//   - createJsonResponseHandler / createJsonErrorResponseHandler /
//     createStatusCodeErrorResponseHandler / createBinaryResponseHandler: the
//     body read by internalhttp.Client.Do (size limit, status text, bytes) and
//     decoded by DoJSONResponse; a TS thrown error is a returned error.
//   - createBinaryStreamResponseHandler and the JSON-lines / event-source
//     handlers: internalhttp.Client.DoStream, which returns the *http.Response
//     whose Body is the stream.
//   - a TS `new Response(null)` is a null body, which fetch gives only to the
//     statuses 101, 103, 204, 205 and 304; Go cannot build a 200 with a null
//     body, so the nearest input is a 204.
//   - TS `cancel()` of the body stream is Close on the Go response body.

// tsPortRHBody records Close (the TS stream `cancel()` callback).
type tsPortRHBody struct {
	io.Reader
	closed atomic.Bool
}

func (b *tsPortRHBody) Close() error { b.closed.Store(true); return nil }

type tsPortRHTransport func(*http.Request) (*http.Response, error)

func (f tsPortRHTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func tsPortRHResponse(status int, statusText, body string, header http.Header) (*http.Response, *tsPortRHBody) {
	b := &tsPortRHBody{Reader: strings.NewReader(body)}
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		StatusCode:    status,
		Status:        strconv.Itoa(status) + " " + statusText,
		Header:        header,
		Body:          b,
		ContentLength: -1,
	}, b
}

func tsPortRHClient(resp *http.Response) *internalhttp.Client {
	return internalhttp.NewClient(internalhttp.Config{
		BaseURL:    "https://api.example.test",
		HTTPClient: &http.Client{Transport: tsPortRHTransport(func(*http.Request) (*http.Response, error) { return resp, nil })},
	})
}

// tsPortRHOversized is TS createOversizedResponse: Content-Length is one byte
// over DEFAULT_MAX_DOWNLOAD_SIZE and the body records its cancellation.
func tsPortRHOversized(status int, statusText, body string) (*http.Response, *tsPortRHBody) {
	resp, b := tsPortRHResponse(status, statusText, body, http.Header{"Content-Length": {strconv.FormatInt(fileutil.DefaultMaxDownloadSize+1, 10)}})
	resp.ContentLength = fileutil.DefaultMaxDownloadSize + 1
	return resp, b
}

func tsPortRHWantOversized(t *testing.T, err error, body *tsPortRHBody) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("err = %v, want one containing 'exceeded maximum size'", err)
	}
	if !body.closed.Load() {
		t.Fatal("the response body was not cancelled")
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler > should return both parsed value and rawValue
func TestTSPortRHJSONHandlerReturnsParsedValueAndRawValue(t *testing.T) {
	// The TS schema {name, age} drops the extra field; the Go target struct does.
	raw := `{"name":"John","age":30,"extraField":"ignored"}`
	resp, _ := tsPortRHResponse(200, "OK", raw, nil)
	var value struct {
		Name string `json:"name"`
		Age  int    `json:"age"`
	}
	got, err := tsPortRHClient(resp).DoJSONResponse(context.Background(), internalhttp.Request{Method: http.MethodGet, Path: "/"}, &value)
	if err != nil {
		t.Fatal(err)
	}
	if value.Name != "John" || value.Age != 30 {
		t.Fatalf("value = %+v, want {John 30}", value)
	}
	// rawValue is the parsed body; Response.Body is its JSON text.
	var rawValue map[string]any
	if err := json.Unmarshal(got.Body, &rawValue); err != nil {
		t.Fatal(err)
	}
	if len(rawValue) != 3 || rawValue["name"] != "John" || rawValue["age"] != float64(30) || rawValue["extraField"] != "ignored" {
		t.Fatalf("raw = %v", rawValue)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler > should reject oversized responses before reading the body
func TestTSPortRHJSONHandlerRejectsOversizedResponse(t *testing.T) {
	resp, body := tsPortRHOversized(200, "OK", "{}")
	var out map[string]any
	err := tsPortRHClient(resp).DoJSON(context.Background(), internalhttp.Request{Method: http.MethodGet, Path: "/"}, &out)
	tsPortRHWantOversized(t, err, body)
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonErrorResponseHandler > should reject oversized responses before reading the body
func TestTSPortRHJSONErrorHandlerRejectsOversizedResponse(t *testing.T) {
	// Go reads the body of a failed response with the same limit before the
	// error body is parsed (TS errorSchema {error: string}).
	resp, body := tsPortRHOversized(500, "Internal Server Error", `{"error":"too large"}`)
	var out map[string]any
	err := tsPortRHClient(resp).DoJSON(context.Background(), internalhttp.Request{Method: http.MethodGet, Path: "/"}, &out)
	tsPortRHWantOversized(t, err, body)
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createStatusCodeErrorResponseHandler > should reject oversized responses before reading the body
func TestTSPortRHStatusCodeErrorHandlerRejectsOversizedResponse(t *testing.T) {
	resp, body := tsPortRHOversized(500, "Internal Server Error", "too large")
	_, err := tsPortRHClient(resp).Do(context.Background(), internalhttp.Request{Method: http.MethodPost, Path: "/", Body: map[string]any{"some": "data"}})
	tsPortRHWantOversized(t, err, body)
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createStatusCodeErrorResponseHandler > should create error with status text and response body
func TestTSPortRHStatusCodeErrorHandlerCreatesErrorWithStatusTextAndBody(t *testing.T) {
	// Not asserted: TS error.url ('test-url') and error.requestBodyValues; the
	// Go HTTPStatusError and ProviderError carry no request URL or request body.
	resp, _ := tsPortRHResponse(404, "Not Found", "Error message", nil)
	got, err := tsPortRHClient(resp).Do(context.Background(), internalhttp.Request{Method: http.MethodPost, Path: "/", Body: map[string]any{"some": "data"}})
	if err != nil {
		t.Fatal(err)
	}
	statusErr := got.StatusError(got.Body)
	if statusErr.Text() != "Not Found" {
		t.Errorf("message = %q, want Not Found", statusErr.Text())
	}
	if statusErr.StatusCode != 404 {
		t.Errorf("statusCode = %d, want 404", statusErr.StatusCode)
	}
	if string(statusErr.Body) != "Error message" {
		t.Errorf("responseBody = %q, want Error message", statusErr.Body)
	}
	perr := providererrors.NewProviderError("test", 0, "", "", statusErr)
	if perr.StatusCode != 404 || perr.ResponseBody != "Error message" {
		t.Errorf("provider error = %+v", perr)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createBinaryResponseHandler > should handle binary response successfully
func TestTSPortRHBinaryHandlerReturnsBytes(t *testing.T) {
	resp, _ := tsPortRHResponse(200, "OK", string([]byte{1, 2, 3, 4}), nil)
	got, err := tsPortRHClient(resp).Do(context.Background(), internalhttp.Request{Method: http.MethodGet, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Body) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("body = %v, want [1 2 3 4]", got.Body)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createBinaryResponseHandler > should throw APICallError when response body is null
func TestTSPortRHBinaryHandlerRejectsNullBody(t *testing.T) {
	// Input differs: TS `new Response(null)` is a 200 with a null body, which Go
	// cannot build; a 204 is the null-body status Go detects.
	err := fileutil.EmptyBinaryBodyError("test", http.StatusNoContent, http.Header{})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) || perr.Message != "Response body is empty" {
		t.Fatalf("err = %v, want APICallError 'Response body is empty'", err)
	}
	if fileutil.EmptyBinaryBodyError("test", http.StatusOK, http.Header{}) != nil {
		t.Fatal("a 200 body is not a null body")
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createBinaryStreamResponseHandler > should pass the response body through as a stream
func TestTSPortRHBinaryStreamHandlerPassesBodyThrough(t *testing.T) {
	// The TS ReadableStream instance check is the Go io.ReadCloser; the
	// collected bytes are asserted.
	resp, _ := tsPortRHResponse(200, "OK", string([]byte{1, 2, 3, 4}), nil)
	got, err := tsPortRHClient(resp).DoStream(context.Background(), internalhttp.Request{Method: http.MethodGet, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	defer got.Body.Close() //nolint:errcheck
	collected, err := io.ReadAll(got.Body)
	if err != nil || string(collected) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("collected = %v, err = %v", collected, err)
	}
}

func tsPortRHWantEmptyBody(t *testing.T, err error) {
	t.Helper()
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) || !providererrors.IsEmptyResponseBodyError(err) {
		t.Fatalf("err = %v, want an EmptyResponseBodyError", err)
	}
	var empty *providererrors.EmptyResponseBodyError
	if !errors.As(err, &empty) || empty.Error() != "Empty response body" {
		t.Fatalf("cause = %v, want 'Empty response body'", empty)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createBinaryStreamResponseHandler > should throw EmptyResponseBodyError when response body is null
func TestTSPortRHBinaryStreamHandlerRejectsNullBody(t *testing.T) {
	// Input differs: a 204 (a null-body status) stands for TS `new Response(null)`;
	// Go wraps the EmptyResponseBodyError in the postToApi APICallError.
	resp, _ := tsPortRHResponse(204, "No Content", "", nil)
	_, err := tsPortRHClient(resp).DoStream(context.Background(), internalhttp.Request{Method: http.MethodGet, Path: "/"})
	tsPortRHWantEmptyBody(t, err)
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > throws EmptyResponseBodyError when the response body is null
func TestTSPortRHJSONLinesHandlerRejectsNullBody(t *testing.T) {
	// Same input difference as the binary stream case: a 204 stands for a null body.
	resp, _ := tsPortRHResponse(204, "No Content", "", nil)
	_, err := tsPortRHClient(resp).DoStream(context.Background(), internalhttp.Request{Method: http.MethodGet, Path: "/"})
	tsPortRHWantEmptyBody(t, err)
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > errors when a line is invalid JSON
func TestTSPortRHJSONLinesHandlerErrorsOnInvalidJSONLine(t *testing.T) {
	// The Go scanner yields rows; the per-row JSON decode is the call site's.
	rows, err := tsPortScanRows(strings.NewReader("{\"id\":\"first\"}\n{invalid}\n"), 64*1024*1024)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %q, err = %v", rows, err)
	}
	var first struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(rows[0]), &first); err != nil || first.ID != "first" {
		t.Fatalf("first row = %+v, err = %v", first, err)
	}
	var second struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(rows[1]), &second); err == nil {
		t.Fatal("the invalid row decoded without an error")
	}
	if providerutils.JSONLineIsBlank([]byte(rows[1])) {
		t.Fatal("the invalid row is not blank")
	}
}
