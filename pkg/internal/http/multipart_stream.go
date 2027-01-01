package http

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"io"
	"net"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// MultipartStreamPart is one part of a streaming multipart/form-data upload
// built by NewMultipartStreamBody. Mirrors TypeScript's MultipartStreamPart
// union ({ type: 'field', name, value } | { type: 'file', name, filename,
// mediaType, content }).
type MultipartStreamPart struct {
	// IsFile discriminates a file part (streamed from Content) from a plain
	// field part (Value written as a string).
	IsFile bool

	// Name is the form field name.
	Name string

	// Value is the field value. Only used when IsFile is false.
	Value string

	// Filename is the file part's reported filename. Only used when IsFile
	// is true.
	Filename string

	// MediaType is the file part's Content-Type. Only used when IsFile is
	// true. Defaults to "application/octet-stream" when empty.
	MediaType string

	// Content is the file part's data, read and copied directly into the
	// multipart body without buffering the whole file in memory. Only used
	// when IsFile is true.
	Content io.Reader

	// FormData writes the file part's header as TS FormData does (a Blob
	// appended to a FormData and sent with postFormDataToApi), not as TS
	// postMultipartStreamToApi does: see providerutils.FormDataFilePartHeader.
	// Callers set it for an inline file TS sends as FormData.
	FormData bool
}

// NewMultipartStreamBody builds a streaming multipart/form-data request body
// from parts, writing them in order (mirrors TypeScript's
// postMultipartStreamToApi: fields are written before the file part so a
// streaming server can read the purpose/metadata fields before consuming the
// potentially large file part). Only the file part's Content is streamed
// lazily via io.Pipe; field values are small and written eagerly.
//
// Returns the request body reader (must be closed by the caller after use;
// closing before it's been fully read cancels the in-flight write goroutine
// and propagates ErrClosedPipe to any pending Content read) and the full
// Content-Type header value, including the boundary.
func NewMultipartStreamBody(parts []MultipartStreamPart) (io.ReadCloser, string, error) {
	boundary, err := randomMultipartBoundary()
	if err != nil {
		return nil, "", err
	}

	pr, pw := io.Pipe()
	body := &multipartBody{pr: pr, parts: parts}
	body.ctx, body.cancel = context.WithCancel(context.Background())

	// A file part's Content is the caller's io.Reader (and io.Closer): its
	// Read runs on this goroutine. A panic or runtime.Goexit there ends the
	// body with that fault as the read error (the request fails with it), and the
	// pipe closes in done, after the fault is known.
	//
	// A Read error is the caller's error value, and net/http formats and
	// inspects the errors of a request body on its own goroutines (a fault of
	// its Error method would end the process, a blocking one would hang the
	// upload): the pipe gets an SDK error that carries the text read through
	// guard.ErrorText instead, bounded by the body's lifetime and transportReadBound.
	var writeErr error
	var readFailure contentReadFailure
	guard.Go("multipart body writer", func() {
		writeErr = writeMultipartParts(pw, boundary, parts, &readFailure)
	}, func(f *guard.Fault) {
		if f != nil {
			writeErr = f
		} else if writeErr != nil && readFailure.set {
			// the pipe is never held hostage by caller code: the text read ends
			// at the body's Close or at transportReadBound, whichever is first
			// (net/http closes the body only after its write loop, which waits
			// for this pipe, returns)
			rctx, cancel := context.WithTimeout(body.ctx, transportReadBound)
			writeErr = &multipartReadError{cause: readFailure.err, text: guard.ErrorText(rctx, "multipart content read error", readFailure.err, multipartReadFallbackText)}
			cancel()
		}
		// pw.CloseWithError(nil) is equivalent to pw.Close(): io.Pipe reports a
		// nil error as io.EOF to the reader side.
		if writeErr == nil {
			body.completed.Store(true)
		}
		_ = pw.CloseWithError(writeErr)
		if writeErr != nil {
			// TS dispose(): release every source part after a failed write
			body.releaseContents()
		}
	})

	return body, "multipart/form-data; boundary=" + boundary, nil
}

// multipartBody is the read side of the pipe. Close tears the upload down the
// way TS createMultipartBody.dispose does: the pipe is closed and every
// closable file Content is released (a blocked Read is interrupted).
type multipartBody struct {
	ctx       context.Context // ends when the body is closed
	cancel    context.CancelFunc
	pr        *io.PipeReader
	parts     []MultipartStreamPart
	once      sync.Once
	completed atomic.Bool // every part was fully written
}

func (b *multipartBody) Read(p []byte) (int, error) { return b.pr.Read(p) }

func (b *multipartBody) Close() error {
	b.cancel()
	err := b.pr.Close()
	b.releaseContents()
	return err
}

func (b *multipartBody) releaseContents() {
	b.once.Do(func() {
		if b.completed.Load() {
			return
		}
		for _, part := range b.parts {
			if !part.IsFile || part.Content == nil {
				continue
			}
			if c, ok := part.Content.(io.Closer); ok {
				// the caller's Close: also reached from the HTTP transport's own
				// goroutine (Body.Close), so a panic or runtime.Goexit of it is
				// survived here, per part (the others still close)
				_ = guard.CallIsolated(context.Background(), "multipart part Close", func() { _ = c.Close() }, nil)
			}
		}
	})
}

// multipartHeaderValue mirrors TS escapeMultipartHeaderValue: CR/LF are
// dropped (no header smuggling) and backslash and quote are escaped.
func multipartHeaderValue(value string) string {
	value = strings.NewReplacer("\r", "", "\n", "").Replace(value)
	return escapeMultipartQuotes(value)
}

func writeMultipartParts(w io.Writer, boundary string, parts []MultipartStreamPart, readFailure *contentReadFailure) error {
	for _, part := range parts {
		disposition := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + multipartHeaderValue(part.Name) + "\""
		if !part.IsFile {
			if _, err := io.WriteString(w, disposition+"\r\n\r\n"+part.Value+"\r\n"); err != nil {
				return err
			}
			continue
		}

		if part.FormData {
			h := providerutils.FormDataFilePartHeader(part.Name, part.Filename, part.MediaType)
			header := "--" + boundary + "\r\nContent-Disposition: " + h.Get("Content-Disposition") + "\r\nContent-Type: " + h.Get("Content-Type") + "\r\n\r\n"
			if _, err := io.WriteString(w, header); err != nil {
				return err
			}
			if part.Content != nil {
				if _, err := io.Copy(w, &trackedReader{r: part.Content, failure: readFailure}); err != nil {
					return err
				}
			}
			if _, err := io.WriteString(w, "\r\n"); err != nil {
				return err
			}
			continue
		}

		// A filename parameter is always emitted (TS defaults it to "blob"):
		// without it multipart parsers treat the part as a scalar field.
		filename := part.Filename
		if filename == "" {
			filename = "blob"
		}
		mediaType := part.MediaType
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		mediaType = strings.NewReplacer("\r", "", "\n", "").Replace(mediaType)
		header := disposition + "; filename=\"" + multipartHeaderValue(filename) + "\"\r\nContent-Type: " + mediaType + "\r\n\r\n"
		if _, err := io.WriteString(w, header); err != nil {
			return err
		}
		if part.Content != nil {
			if _, err := io.Copy(w, &trackedReader{r: part.Content, failure: readFailure}); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(w, "\r\n"); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "--"+boundary+"--\r\n")
	return err
}

func escapeMultipartQuotes(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return replacer.Replace(s)
}

// randomMultipartBoundary returns a random boundary prefixed
// "ai-sdk-multipart-", matching the TS SDK's postMultipartStreamToApi
// boundary naming for easier cross-SDK debugging.
func randomMultipartBoundary() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "ai-sdk-multipart-" + hex.EncodeToString(buf), nil
}

// contentReadFailure records the error a file part's Content returned from
// Read. It is written and read on the body's writer goroutine only.
type contentReadFailure struct {
	err error
	set bool
}

// trackedReader remembers the first Read error that is not io.EOF.
type trackedReader struct {
	r       io.Reader
	failure *contentReadFailure
}

func (t *trackedReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && err != io.EOF && !t.failure.set {
		t.failure.err, t.failure.set = err, true
	}
	return n, err
}

// multipartReadFallbackText is the text of a Content read error whose Error
// method faulted or did not return in time.
const multipartReadFallbackText = "the file content could not be read"

// multipartReadError is the SDK error a failed Content read leaves in the
// pipe: the text of the caller's error, read once, without the error itself
// (no method of the caller's value runs on net/http's goroutines).
//
// The caller's error is kept in cause and is NOT reachable through Unwrap, Is
// or As (net/http walks the chain on its own goroutines): transportErrorFor
// adds it to the chain of the error it returns to the caller, who runs its
// methods on its own goroutine.
type multipartReadError struct {
	text  string
	cause error
}

func (e *multipartReadError) Error() string { return e.text }

// multipartConnPoll is how often an upload whose connection is known checks
// whether the connection was closed (see watchRequest).
var multipartConnPoll = 100 * time.Millisecond

// watchRequest returns ctx with a client trace that watches the connection
// the request is sent on, and the function that ends the watch (call it when
// the request returned). When the connection is closed while the body is
// still being written, the body is closed (TS: the failed fetch disposes the
// multipart body and cancels the pending source read). Closing a body that
// was already written completely releases nothing (releaseContents), so a
// connection closed after the last byte is harmless.
//
// net/http's HTTP/1 transport does not end the request body when the server
// closes the connection: it waits for its write loop, which waits in the
// body's Read for the next bytes of a file part, so without this the
// request would not return until the caller's source yields.
func (b *multipartBody) watchRequest(ctx context.Context) (context.Context, func()) {
	stop := make(chan struct{})
	var once sync.Once
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { b.startWatch(info.Conn, stop) }}
	return httptrace.WithClientTrace(ctx, trace), func() { once.Do(func() { close(stop) }) }
}

// startWatch watches conn until stop is closed, when conn offers a probe
// (connClosedProbe); it reports whether a watch was started.
func (b *multipartBody) startWatch(conn net.Conn, stop <-chan struct{}) bool {
	closed := connClosedProbe(conn)
	if closed == nil {
		return false
	}
	guard.Go("multipart connection watch", func() { b.watchConn(closed, stop) }, b.watchEnded)
	return true
}

// watchEnded is the done of the watch goroutine: a fault of it tears the
// upload down (fail closed).
func (b *multipartBody) watchEnded(f *guard.Fault) {
	if f != nil {
		_ = b.Close()
	}
}

func (b *multipartBody) watchConn(closed func() bool, stop <-chan struct{}) {
	ticker := time.NewTicker(multipartConnPoll)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-b.ctx.Done():
			return
		case <-ticker.C:
			if closed() {
				_ = b.Close()
				return
			}
		}
	}
}

// connClosedProbe returns a check that reports whether conn (or the network
// connection under a TLS connection) has been closed, without reading from
// or writing to it; nil when the connection offers no such check.
func connClosedProbe(conn net.Conn) func() bool {
	for range 4 {
		switch c := conn.(type) {
		case *tls.Conn:
			conn = c.NetConn()
		case syscall.Conn:
			rc, err := c.SyscallConn()
			if err != nil {
				return nil
			}
			// Control fails once the file descriptor is closed
			return func() bool { return rc.Control(func(uintptr) {}) != nil }
		default:
			inner, ok := conn.(interface{ NetConn() net.Conn })
			if !ok {
				return nil
			}
			conn = inner.NetConn()
		}
	}
	return nil
}
