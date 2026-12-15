package providerutils_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS readResponseWithSizeLimit is Go fileutil.ReadResponseWithSizeLimit(resp,
// url, maxBytes). Go idiom: the TS Response body is resp.Body with an
// io.Reader that returns 4-byte chunks (the TS mock's chunk size), a null body is
// a nil Body, `DownloadError.isInstance` is errors.As to *providererrors.DownloadError.
// Not asserted anywhere here: body cancellation (`cancelled()`), stream locks:
// the Go function never closes the body ("The body is not closed"), the caller
// closes it.

func tsPortSizeLimitResponse(body []byte, contentLength string) *http.Response {
	h := http.Header{}
	if contentLength != "" {
		h.Set("Content-Length", contentLength)
	}
	r := &tsPortChunkReader{}
	for i := 0; i < len(body); i += 4 {
		end := i + 4
		if end > len(body) {
			end = len(body)
		}
		r.chunks = append(r.chunks, append([]byte(nil), body[i:end]...))
	}
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Body: io.NopCloser(r)}
}

func tsPortWantDownloadError(t *testing.T, err error, contains string) {
	t.Helper()
	var de *providererrors.DownloadError
	if !errors.As(err, &de) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), contains)
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should read a $name correctly
func TestTSPortReadResponseWithSizeLimitReadsChunkWithNonzeroOffset(t *testing.T) {
	// TS runs this for a Uint8Array at byte offset 17 and for a Node Buffer
	// over the same backing buffer; both are a []byte sub-slice in Go.
	backing := make([]byte, 64*1024)
	chunk := backing[17:20]
	copy(chunk, []byte{1, 2, 3})
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(&tsPortChunkReader{chunks: [][]byte{chunk}})}
	got, err := fileutil.ReadResponseWithSizeLimit(resp, "http://example.com/file", 0)
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Fatalf("got %v, %v; want [1 2 3]", got, err)
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should read response within limit successfully
func TestTSPortReadResponseWithSizeLimitReadsWithinLimit(t *testing.T) {
	data := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	got, err := fileutil.ReadResponseWithSizeLimit(tsPortSizeLimitResponse(data, "8"), "http://example.com/file", 100)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("got %v, %v; want %v", got, err, data)
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should reject when Content-Length exceeds limit (early check)
func TestTSPortReadResponseWithSizeLimitRejectsContentLengthAboveLimit(t *testing.T) {
	_, err := fileutil.ReadResponseWithSizeLimit(tsPortSizeLimitResponse(make([]byte, 10), "1000"), "http://example.com/large", 100)
	tsPortWantDownloadError(t, err, "Content-Length: 1000")
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should abort when streamed bytes exceed limit
func TestTSPortReadResponseWithSizeLimitAbortsWhenStreamedBytesExceedLimit(t *testing.T) {
	_, err := fileutil.ReadResponseWithSizeLimit(tsPortSizeLimitResponse(bytes.Repeat([]byte{42}, 200), ""), "http://example.com/streaming", 50)
	tsPortWantDownloadError(t, err, "exceeded maximum size of 50 bytes")
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should preserve streamed size-limit errors when cancellation fails
func TestTSPortReadResponseWithSizeLimitStreamedSizeErrorMessage(t *testing.T) {
	// Not asserted: the failing cancel() and the unlocked stream (no cancel in Go).
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(&tsPortChunkReader{chunks: [][]byte{{1, 2}}})}
	_, err := fileutil.ReadResponseWithSizeLimit(resp, "http://example.com/streaming", 1)
	tsPortWantDownloadError(t, err, "")
	var de *providererrors.DownloadError
	_ = errors.As(err, &de)
	if de.Message != "Download of http://example.com/streaming exceeded maximum size of 1 bytes." {
		t.Fatalf("message = %q, want the exact TS message", de.Message)
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should handle lying Content-Length (says small, sends large)
func TestTSPortReadResponseWithSizeLimitHandlesLyingContentLength(t *testing.T) {
	_, err := fileutil.ReadResponseWithSizeLimit(tsPortSizeLimitResponse(bytes.Repeat([]byte{42}, 200), "10"), "http://example.com/liar", 50)
	tsPortWantDownloadError(t, err, "exceeded maximum size of 50 bytes")
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should handle empty body (null)
func TestTSPortReadResponseWithSizeLimitHandlesNullBody(t *testing.T) {
	got, err := fileutil.ReadResponseWithSizeLimit(&http.Response{StatusCode: 200, Header: http.Header{}}, "http://example.com/empty", 100)
	if err != nil || len(got) != 0 || got == nil {
		t.Fatalf("got %v (nil %v), %v; want an empty non-nil slice", got, got == nil, err)
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should handle empty body (zero-length)
func TestTSPortReadResponseWithSizeLimitHandlesZeroLengthBody(t *testing.T) {
	got, err := fileutil.ReadResponseWithSizeLimit(tsPortSizeLimitResponse(nil, ""), "http://example.com/empty", 100)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want empty", got, err)
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should respect custom maxBytes
func TestTSPortReadResponseWithSizeLimitRespectsCustomMaxBytes(t *testing.T) {
	data := bytes.Repeat([]byte{1}, 10)
	got, err := fileutil.ReadResponseWithSizeLimit(tsPortSizeLimitResponse(data, "10"), "http://example.com/custom", 10)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("got %v, %v; want %v", got, err, data)
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should reject at exact boundary (maxBytes + 1)
func TestTSPortReadResponseWithSizeLimitRejectsAtExactBoundary(t *testing.T) {
	_, err := fileutil.ReadResponseWithSizeLimit(tsPortSizeLimitResponse(bytes.Repeat([]byte{1}, 11), ""), "http://example.com/boundary", 10)
	tsPortWantDownloadError(t, err, "")
}
