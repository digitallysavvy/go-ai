package providerutils_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// The TS readResponseWithSizeLimit({ onChunk }) streaming form is
// fileutil.DownloadToWriter(ctx, url, writer, opts): the callback is the
// writer, a chunk is one Write call, `cancelled()` is the response body being
// closed, and the request goes through an injected RoundTripper (the TS mock
// Response). Go idiom: the function returns an error (nil on success) instead
// of the collected bytes, so the TS "result is an empty Uint8Array" assertion is
// not made.

// tsPortChunkWriter records every Write call; failAt > 0 fails that call.
type tsPortChunkWriter struct {
	writes [][]byte
	failAt int
	err    error
}

func (w *tsPortChunkWriter) Write(p []byte) (int, error) {
	w.writes = append(w.writes, append([]byte(nil), p...))
	if w.failAt > 0 && len(w.writes) == w.failAt {
		return 0, w.err
	}
	return len(p), nil
}

func (w *tsPortChunkWriter) all() []byte {
	var out []byte
	for _, c := range w.writes {
		out = append(out, c...)
	}
	return out
}

func tsPortChunkedTransport(body []byte, contentLength string) (*tsPortDLTransport, *tsPortClosedBody) {
	resp := tsPortSizeLimitResponse(body, contentLength)
	cb := &tsPortClosedBody{Reader: resp.Body}
	return &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		r := tsPortDLResponse(200, "200 OK", nil, cb)
		if contentLength != "" {
			r.Header.Set("Content-Length", contentLength)
		}
		return r, nil
	}}}, cb
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > onChunk > should pass the chunks to the callback instead of collecting them
func TestTSPortDownloadToWriterPassesChunksToCallback(t *testing.T) {
	data := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9}
	tr, _ := tsPortChunkedTransport(data, "")
	w := &tsPortChunkWriter{}
	err := fileutil.DownloadToWriter(context.Background(), "http://example.com/file", w, tsPortBlobOptions(tr))
	if err != nil {
		t.Fatal(err)
	}
	if got := w.all(); string(got) != string(data) {
		t.Fatalf("writer received %v, want %v", got, data)
	}
}

// The TS case "onChunk > should enforce the limit before passing a chunk on"
// is red and lives in ts_port_download_to_writer_red_test.go (tag tsportred).

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > onChunk > should reject on Content-Length above the limit before reading
// Not asserted: that no body byte is read. DownloadToWriter discards up to 512
// bytes of the body of a rejected response (so the connection can be reused);
// the writer is never called and the body is closed, which are the TS assertions
// (onChunk not called, body cancelled).
func TestTSPortDownloadToWriterRejectsContentLengthAboveLimit(t *testing.T) {
	tr, body := tsPortChunkedTransport(make([]byte, 10), "1000")
	w := &tsPortChunkWriter{}
	opts := tsPortBlobOptions(tr)
	opts.MaxSize = 100
	err := fileutil.DownloadToWriter(context.Background(), "http://example.com/file", w, opts)
	if err == nil || !strings.Contains(err.Error(), "Content-Length: 1000") {
		t.Fatalf("error = %v, want one naming Content-Length: 1000", err)
	}
	if len(w.writes) != 0 {
		t.Fatalf("writer called %d times, want 0", len(w.writes))
	}
	if !body.wasClosed() {
		t.Fatal("body was not closed")
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > onChunk > should cancel the body and reject with the error of the callback
// Go idiom: the callback error is wrapped in a DownloadError; errors.Is finds it
// (TS rejects with the very same Error object).
func TestTSPortDownloadToWriterRejectsWithErrorOfCallback(t *testing.T) {
	tr, body := tsPortChunkedTransport(make([]byte, 10), "")
	failure := errors.New("callback failed")
	w := &tsPortChunkWriter{failAt: 1, err: failure}
	err := fileutil.DownloadToWriter(context.Background(), "http://example.com/file", w, tsPortBlobOptions(tr))
	if !errors.Is(err, failure) {
		t.Fatalf("error = %v, want it to wrap the callback error", err)
	}
	if !body.wasClosed() {
		t.Fatal("body was not closed")
	}
}

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > onChunk > should enforce the limit before passing a chunk on
// Chunks of 4 bytes, 15 bytes, limit 10: TS passes two chunks (8 bytes) and
// rejects before the third (12 > 10). DownloadToWriter copies through
// io.LimitReader(body, MaxSize+1), so the writer also receives the chunk that
// crosses the limit (up to MaxSize+1 bytes in total) before the error.
func TestTSPortDownloadToWriterEnforcesLimitBeforePassingChunkOn(t *testing.T) {
	tr, body := tsPortChunkedTransport(make([]byte, 15), "")
	w := &tsPortChunkWriter{}
	opts := tsPortBlobOptions(tr)
	opts.MaxSize = 10
	err := fileutil.DownloadToWriter(context.Background(), "http://example.com/file", w, opts)
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if len(w.writes) != 2 {
		t.Fatalf("writer called %d times (%d bytes), want 2 times", len(w.writes), len(w.all()))
	}
	if !body.wasClosed() {
		t.Fatal("body was not closed")
	}
}
