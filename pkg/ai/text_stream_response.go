package ai

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TextStreamResponseInit mirrors the TypeScript ResponseInit shape used by
// createTextStreamResponse.
type TextStreamResponseInit struct {
	Status     int
	StatusText string
	// Headers sets one value per header name.
	Headers map[string]string
	// HeaderValues adds every value of each header, in order, after
	// Headers: the TS Headers / header-pair form, for a header that repeats
	// such as Set-Cookie.
	HeaderValues http.Header
}

// CreateTextStreamResponse creates an HTTP response with a plain-text body from
// stream text chunks.
func CreateTextStreamResponse(ctx context.Context, result *StreamTextResult) (*http.Response, error) {
	return CreateTextStreamResponseWithInit(ctx, result, nil)
}

// CreateTextStreamResponseWithInit creates an HTTP response with optional status,
// status text, and headers.
func CreateTextStreamResponseWithInit(ctx context.Context, result *StreamTextResult, init *TextStreamResponseInit) (*http.Response, error) {
	if result == nil {
		return nil, fmt.Errorf("result is required")
	}
	return CreateTextStreamResponseFromStream(ctx, result.NewStream(), init)
}

// CreateTextStreamResponseFromStream creates an HTTP response with a plain-text
// body from a provider text stream.
func CreateTextStreamResponseFromStream(ctx context.Context, stream provider.TextStream, init *TextStreamResponseInit) (*http.Response, error) {
	if stream == nil {
		return nil, fmt.Errorf("stream is required")
	}
	status, statusText, headers := textStreamResponseHead(init)
	pr, pw := io.Pipe()
	// A cancelled ctx also ends a write blocked on an unread body.
	stop := context.AfterFunc(ctx, func() { _ = pw.CloseWithError(context.Cause(ctx)) })
	// The body ends with the error that ended the stream, so a reader does not
	// take a truncated body for a complete one. A panic in the caller's
	// stream, and runtime.Goexit, end it with an error too: done closes the
	// body after the fault is known.
	var pipeErr error
	guard.Go("text stream", func() {
		pipeErr = PipeTextStreamToWriter(ctx, stream, pw)
	}, func(f *guard.Fault) {
		if f != nil {
			pipeErr = f
		}
		_ = pw.CloseWithError(pipeErr)
		stop()
	})
	return &http.Response{
		StatusCode: status,
		Status:     statusText,
		Header:     headers,
		Body:       pr,
	}, nil
}

// textStreamResponseHead resolves the status and headers for a plain-text
// stream response. Mirrors TS prepareHeaders with the text/plain default.
func textStreamResponseHead(init *TextStreamResponseInit) (int, string, http.Header) {
	status := http.StatusOK
	statusText := ""
	headers := http.Header{}
	if init != nil {
		if init.Status != 0 {
			status = init.Status
		}
		statusText = init.StatusText
		for key, value := range init.Headers {
			headers.Set(key, value)
		}
		for key, values := range init.HeaderValues {
			for _, value := range values {
				headers.Add(key, value)
			}
		}
	}
	// TS prepareHeaders: a default only for a header the init does not set.
	if _, set := headers["Content-Type"]; !set {
		headers.Set("Content-Type", "text/plain; charset=utf-8")
	}
	return status, statusText, headers
}

// writeResponseHead sets headers and writes the status code when w is an
// http.ResponseWriter, the way TS writeToServerResponse calls setHeaders and
// writeHead on a Node ServerResponse. Headers already set on w are kept
// unless headers names them. Other writers get only the body. net/http
// cannot send a custom reason phrase, so a status text is not used here.
func writeResponseHead(w io.Writer, status int, headers http.Header) {
	rw, ok := w.(http.ResponseWriter)
	if !ok {
		return
	}
	for key, values := range headers {
		rw.Header()[key] = values
	}
	rw.WriteHeader(status)
}

// PipeTextStreamToResponse writes text chunks to w as UTF-8 text. When w is
// an http.ResponseWriter it first writes status 200 and
// Content-Type: text/plain; charset=utf-8, like TS pipeTextStreamToResponse.
func PipeTextStreamToResponse(ctx context.Context, result *StreamTextResult, w io.Writer) error {
	return PipeTextStreamToResponseWithInit(ctx, result, w, nil)
}

// PipeTextStreamToResponseWithInit is PipeTextStreamToResponse with an
// optional status and headers, which override the defaults.
func PipeTextStreamToResponseWithInit(ctx context.Context, result *StreamTextResult, w io.Writer, init *TextStreamResponseInit) error {
	if result == nil {
		return fmt.Errorf("result is required")
	}
	if w == nil {
		return fmt.Errorf("writer is required")
	}
	status, _, headers := textStreamResponseHead(init)
	writeResponseHead(w, status, headers)
	return PipeTextStreamToWriter(ctx, result.NewStream(), w)
}

// PipeTextStreamToWriter writes text delta chunks from a provider stream to w as
// UTF-8 text.
//
// If writing to w fails, or ctx is done, before the stream finishes (the Go
// analogs of a client disconnecting mid response -- a failed write, or a
// cancelled *http.Request.Context()), stream is closed before the error is
// returned so any upstream resources it holds (for example an open provider
// HTTP connection) are released instead of being silently abandoned
// mid-stream. Mirrors TS write-to-server-response.ts's client-disconnect
// handling, which cancels the source reader on a premature close (TS
// #21578).
func PipeTextStreamToWriter(ctx context.Context, stream provider.TextStream, w io.Writer) error {
	if stream == nil {
		return fmt.Errorf("stream is required")
	}
	if w == nil {
		return fmt.Errorf("writer is required")
	}
	bw := bufio.NewWriter(w)
	// flusher is the Go equivalent of TS write-to-server-response.ts's
	// `(response as FlushableServerResponse).flush` (e.g. a compressing
	// ServerResponse middleware exposing a manual flush): an
	// http.ResponseWriter wrapped by gzip/compression middleware commonly
	// implements http.Flusher so a chunked/compressed write actually reaches
	// the client instead of sitting in the compressor's internal buffer.
	flusher, _ := w.(http.Flusher)

	loopErr := func() error {
		for {
			select {
			case <-ctx.Done():
				// ctx is the Go-idiomatic way a caller detects a
				// disconnected client (e.g. an *http.Request's Context,
				// which net/http cancels when the client connection
				// closes) -- the same "client disconnected" condition a
				// write failure signals below, just observed a different
				// way. Close for the same reason: leaving stream open
				// would leak its upstream resources (e.g. an open provider
				// HTTP connection) until the provider's own response ends
				// on its own.
				_ = stream.Close()
				return ctx.Err()
			default:
			}
			chunk, err := stream.Next()
			if err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
			if chunk.Type == provider.ChunkTypeText && chunk.Text != "" {
				if _, err := bw.WriteString(chunk.Text); err != nil {
					_ = stream.Close()
					return err
				}
				// Flush after every chunk (audit row b9ac19f, WG-MISC): TS
				// calls response.write()+flush() per chunk instead of
				// buffering, so a consumer streaming this response sees
				// output incrementally instead of in bufio's default 4 KiB
				// blocks.
				if err := bw.Flush(); err != nil {
					_ = stream.Close()
					return err
				}
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}()

	// A failing writer must surface an error even on a short stream: the
	// deferred bw.Flush() this replaced discarded its return value entirely
	// (hand-off/WG-MISC item 7f6650b: "response piping returns [an error] so
	// write errors are catchable").
	if flushErr := bw.Flush(); flushErr != nil && loopErr == nil {
		_ = stream.Close()
		return flushErr
	}
	return loopErr
}

// ToTextStream converts a provider text stream into text delta and error
// channels. Only text-delta chunks are emitted, matching the TypeScript
// toTextStream helper.
func ToTextStream(ctx context.Context, stream provider.TextStream) (<-chan string, <-chan error) {
	out := make(chan string)
	errCh := make(chan error, 1)
	// A panic in the caller's stream must not end the process, and
	// runtime.Goexit must not end the text stream as if it had finished: both
	// are reported on errCh, by done, before the channels close.
	guard.Go("text stream", func() {
		if stream == nil {
			errCh <- fmt.Errorf("stream is required")
			return
		}
		for {
			select {
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			default:
			}
			chunk, err := stream.Next()
			if err != nil {
				if err != io.EOF {
					errCh <- err
				}
				return
			}
			if chunk.Type != provider.ChunkTypeText {
				continue
			}
			select {
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			case out <- chunk.Text:
			}
		}
	}, func(f *guard.Fault) {
		if f != nil {
			select {
			case errCh <- f:
			default:
			}
		}
		close(errCh)
		close(out)
	})
	return out, errCh
}

// ConsumeStream drains a text stream until completion.
func ConsumeStream(ctx context.Context, stream provider.TextStream) error {
	if stream == nil {
		return fmt.Errorf("stream is required")
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		_, err := stream.Next()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}
