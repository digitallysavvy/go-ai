package http

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

type successBodyRoundTrip func(*http.Request) (*http.Response, error)

func (f successBodyRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// successBodyFailingReader yields data once, then fails with err.
type successBodyFailingReader struct {
	data []byte
	err  error
}

func (r *successBodyFailingReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

func (r *successBodyFailingReader) Close() error { return nil }

// successBodyStubClient answers every request with a 200 SSE response whose
// body is body.
func successBodyStubClient(body io.ReadCloser) *Client {
	return NewClient(Config{BaseURL: "http://stub.invalid", HTTPClient: &http.Client{Transport: successBodyRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"X-Request-Id": {"request-id"}, "Content-Type": {"text/event-stream"}}, Body: body, Request: r}, nil
	})}})
}

// successBodyRun reads the stream through the SSE parser on a goroutine with
// a watchdog and returns the events' data and the final error.
func successBodyRun(t *testing.T, ctx context.Context, c *Client, req Request, onFirst func()) ([]string, error) {
	t.Helper()
	type result struct {
		data []string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := c.DoStream(ctx, req)
		if err != nil {
			done <- result{nil, err}
			return
		}
		defer resp.Body.Close() //nolint:errcheck
		p := streaming.NewSSEParser(resp.Body)
		var data []string
		for {
			ev, err := p.Next()
			if err != nil {
				done <- result{data, err}
				return
			}
			data = append(data, ev.Data)
			if len(data) == 1 && onFirst != nil {
				onFirst()
			}
		}
	}()
	select {
	case r := <-done:
		return r.data, r.err
	case <-time.After(20 * time.Second):
		t.Fatal("watchdog: the stream did not end")
		return nil, nil
	}
}

func wantSuccessfulResponseFailure(t *testing.T, err error, retryable bool) *providererrors.ProviderError {
	t.Helper()
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v (%T), want the ProviderError \"Failed to process successful response\"", err, err)
	}
	if pe.Message != "Failed to process successful response" || pe.StatusCode != 200 || pe.ResponseHeaders["x-request-id"] != "request-id" {
		t.Fatalf("ProviderError = message %q status %d headers %v, want the TS message, 200 and x-request-id", pe.Message, pe.StatusCode, pe.ResponseHeaders)
	}
	if pe.IsRetryable() != retryable {
		t.Fatalf("IsRetryable() = %v, want %v", pe.IsRetryable(), retryable)
	}
	if got := TransportError(err); got != err {
		t.Fatalf("TransportError re-wrapped the failure: %v", got)
	}
	if strings.Contains(err.Error(), "Cannot connect to API") {
		t.Fatalf("err = %q reads as a connection failure", err.Error())
	}
	return pe
}

// successBodyDroppingServer sends one SSE event with an x-request-id header
// and then drops the connection in the middle of the chunked body.
func successBodyDroppingServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "request-id")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"value\":\"partial\"}\n\n")
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Ported on a real connection: the server sends one event and then drops the
// connection (Go cannot build the TS input, a TypeError "terminated" whose
// cause has code UND_ERR_SOCKET; the nearest Go input is the socket closed
// in the middle of the body, read as io.ErrUnexpectedEOF). Asserted as in
// TS: the event is delivered, then the read fails with "Failed to process
// successful response", retryable, status 200, the x-request-id response
// header and the read error as cause (errors.Is).
// TS: packages/provider-utils/src/response-handler.test.ts :: createEventSourceResponseHandler > should preserve context and mark response body socket errors as retryable
func TestStreamBodySocketErrorIsRetryableSuccessfulResponseFailure(t *testing.T) {
	c := NewClient(Config{BaseURL: successBodyDroppingServer(t).URL})
	data, err := successBodyRun(t, context.Background(), c, Request{Method: http.MethodPost, Path: "/", Body: map[string]string{"prompt": "test"}}, nil)
	if len(data) != 1 || data[0] != `{"value":"partial"}` {
		t.Fatalf("events = %q, want the one partial event", data)
	}
	pe := wantSuccessfulResponseFailure(t, err, true)
	if !errors.Is(err, io.ErrUnexpectedEOF) || !errors.Is(pe.Cause, io.ErrUnexpectedEOF) {
		t.Fatalf("the read error is not the cause: %v", err)
	}
}

// RawBodyReadErrors (TS createJsonLinesResponseHandler, which reads
// response.body itself) hands out the read error unchanged.
func TestStreamBodyRawBodyReadErrorsKeepTheReadError(t *testing.T) {
	c := NewClient(Config{BaseURL: successBodyDroppingServer(t).URL})
	_, err := successBodyRun(t, context.Background(), c, Request{Method: http.MethodGet, Path: "/", RawBodyReadErrors: true}, nil)
	var pe *providererrors.ProviderError
	if errors.As(err, &pe) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v (%T), want the raw unexpected EOF", err, err)
	}
}

// A read error that is not a network failure is wrapped too, but not
// retryable (TS: an APICallError of a 200 response with no network code in
// its cause chain); errors.Is and errors.As still reach it, and every later
// Read returns the same failure.
func TestStreamBodyOtherReadErrorIsNotRetryable(t *testing.T) {
	cause := errors.New("test: decoder broke")
	body := &successBodyFailingReader{data: []byte("data: one\n\n"), err: cause}
	c := successBodyStubClient(body)
	resp, err := c.DoStream(context.Background(), Request{Method: http.MethodGet, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	if string(b) != "data: one\n\n" {
		t.Fatalf("body = %q", b)
	}
	pe := wantSuccessfulResponseFailure(t, err, false)
	if !errors.Is(err, cause) || pe.Cause != cause {
		t.Fatalf("cause not reachable: %v", err)
	}
	if _, again := resp.Body.Read(make([]byte, 8)); again != err {
		t.Fatalf("second Read = %v, want the same failure", again)
	}
}

// An abort is never wrapped: a canceled request context, a cancellation or a
// deadline in the read error (an http.Client Timeout), and a read after the
// consumer's own Close.
func TestStreamBodyAbortIsNotWrapped(t *testing.T) {
	t.Run("caller cancel on a real connection keeps its cause", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: one\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		defer srv.Close()
		defer close(release)
		cause := errors.New("test: caller gave up")
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		_, err := successBodyRun(t, ctx, NewClient(Config{BaseURL: srv.URL}), Request{Method: http.MethodGet, Path: "/"}, func() { cancel(cause) })
		var pe *providererrors.ProviderError
		// net/http returns the context's cause (Go 1.27) or
		// context.Canceled; either way it is not wrapped.
		if errors.As(err, &pe) || (!errors.Is(err, cause) && !errors.Is(err, context.Canceled)) {
			t.Fatalf("err = %v (%T), want the unwrapped cancellation", err, err)
		}
		if context.Cause(ctx) != cause {
			t.Fatalf("context cause = %v, want the caller's", context.Cause(ctx))
		}
	})
	for name, readErr := range map[string]error{
		"deadline":             context.DeadlineExceeded,
		"cancellation":         context.Canceled,
		"http.Client timeout":  &clientTimeoutReadError{},
		"wrapped cancellation": errors.Join(errors.New("test: stream"), context.Canceled),
		"wrapped deadline":     errors.Join(errors.New("test: stream"), context.DeadlineExceeded),
	} {
		t.Run(name, func(t *testing.T) {
			c := successBodyStubClient(&successBodyFailingReader{err: readErr})
			resp, err := c.DoStream(context.Background(), Request{Method: http.MethodGet, Path: "/"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.ReadAll(resp.Body)
			if err != readErr {
				t.Fatalf("err = %v (%T), want the read error unchanged", err, err)
			}
		})
	}
	t.Run("read after Close", func(t *testing.T) {
		closedErr := errors.New("test: read on closed body")
		c := successBodyStubClient(&successBodyFailingReader{err: closedErr})
		resp, err := c.DoStream(context.Background(), Request{Method: http.MethodGet, Path: "/"})
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if _, err := resp.Body.Read(make([]byte, 8)); err != closedErr {
			t.Fatalf("err = %v, want the read error unchanged after Close", err)
		}
	})
}

// clientTimeoutReadError is what net/http returns for an http.Client Timeout
// while the body is read.
type clientTimeoutReadError struct{}

func (*clientTimeoutReadError) Error() string {
	return "net/http: request canceled (Client.Timeout exceeded while reading body)"
}
func (*clientTimeoutReadError) Timeout() bool   { return true }
func (*clientTimeoutReadError) Temporary() bool { return true }

// successBodyCycle is an error whose Unwrap chain never ends.
type successBodyCycle struct{ next *successBodyCycle }

func (e *successBodyCycle) Error() string { return "test: cyclic read error" }
func (e *successBodyCycle) Unwrap() error { return e.next }

// A read error with a cyclic Unwrap chain is classified with the bounded walk:
// the read returns at once with the non-retryable failure.
func TestStreamBodyCyclicReadErrorStaysBounded(t *testing.T) {
	cyc := &successBodyCycle{}
	cyc.next = cyc
	c := successBodyStubClient(&successBodyFailingReader{err: cyc})
	resp, err := c.DoStream(context.Background(), Request{Method: http.MethodGet, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := resp.Body.Read(make([]byte, 8))
		done <- err
	}()
	select {
	case err := <-done:
		pe, ok := err.(*providererrors.ProviderError)
		if !ok || pe.Message != "Failed to process successful response" || pe.IsRetryable() || pe.Cause != cyc {
			t.Fatalf("err = %v (%T), want the non-retryable failure with the cyclic cause", err, err)
		}
		if got := TransportError(err); got != err {
			t.Fatalf("TransportError re-wrapped it: %v", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("watchdog: the read did not return")
	}
}

// Differential: an ordinary stream reads byte for byte the same through the
// wrapper and ends with io.EOF.
func TestStreamBodyOrdinaryStreamUnchanged(t *testing.T) {
	payload := "data: {\"a\":1}\n\nevent: x\ndata: two\n\ndata: [DONE]\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range strings.SplitAfter(payload, "\n\n") {
			_, _ = io.WriteString(w, part)
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()
	c := NewClient(Config{BaseURL: srv.URL})
	for _, raw := range []bool{false, true} {
		resp, err := c.DoStream(context.Background(), Request{Method: http.MethodGet, Path: "/", RawBodyReadErrors: raw})
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		_, err = io.Copy(&buf, resp.Body)
		_ = resp.Body.Close()
		if err != nil || buf.String() != payload {
			t.Fatalf("raw=%v: body = %q, err = %v; want the payload and no error", raw, buf.String(), err)
		}
		if _, wrapped := resp.Body.(*successBody); wrapped == raw {
			t.Fatalf("raw=%v: body type %T", raw, resp.Body)
		}
	}
}
