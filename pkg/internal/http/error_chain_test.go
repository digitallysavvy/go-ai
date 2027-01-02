package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var errCallerSentinel = errors.New("caller sentinel")

type callerTypedError struct{ code int }

func (e *callerTypedError) Error() string { return "caller typed error" }

type chainRoundTripper func(*http.Request) (*http.Response, error)

func (f chainRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// For an ordinary error of a caller's RoundTripper, errors.Is and errors.As
// through the error the client returns find the caller's own error, as before
// the error was read through guard.Inspect; the text and the retry class are
// unchanged.
// Spec-Change: v0.6.0 ruling 39, such an error is returned as is (TS
// handleFetchError): its own text, not retryable.
func TestOrdinaryTransportErrorKeepsItsChain(t *testing.T) {
	typed := &callerTypedError{code: 7}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"sentinel", errCallerSentinel},
		{"wrapped sentinel", errors.Join(errors.New("context"), errCallerSentinel)},
		{"typed", typed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient(Config{BaseURL: "http://example.test", HTTPClient: &http.Client{Transport: chainRoundTripper(func(*http.Request) (*http.Response, error) {
				return nil, tc.err
			})}})
			err := c.DoJSON(context.Background(), Request{Method: http.MethodGet, Path: "/"}, &map[string]any{})
			if err == nil {
				t.Fatal("no error")
			}
			if !errors.Is(err, tc.err) {
				t.Fatalf("errors.Is(%v, %v) = false", err, tc.err)
			}
			var got *callerTypedError
			if tc.err == error(typed) && (!errors.As(err, &got) || got != typed) {
				t.Fatalf("errors.As lost the typed error: %v", err)
			}
			if strings.HasPrefix(err.Error(), "Cannot connect to API: ") || !strings.Contains(err.Error(), tc.err.Error()) {
				t.Fatalf("text = %q, want the caller's error text as is", err.Error())
			}
			if r, ok := err.(interface{ IsRetryable() bool }); ok && r.IsRetryable() {
				t.Fatalf("%T is retryable", err)
			}
		})
	}
}

// A failed upload still lets the caller find its own reader error through
// errors.Is / errors.As (its methods run on the caller's goroutine), while the
// error the pipe hands net/http is the SDK's.
func TestMultipartReadErrorReachesTheCallerChain(t *testing.T) {
	typed := &callerTypedError{code: 9}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"sentinel", errCallerSentinel},
		{"typed", typed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body) }))
			defer srv.Close()
			body, contentType, err := NewMultipartStreamBody([]MultipartStreamPart{{IsFile: true, Name: "f", Content: faultReader{tc.err}}})
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close() //nolint:errcheck
			c := NewClient(Config{BaseURL: srv.URL})
			_, err = c.Do(context.Background(), Request{Method: http.MethodPost, Path: "/", Body: body, Headers: map[string]string{"Content-Type": contentType}})
			if err == nil {
				t.Fatal("the upload succeeded")
			}
			if !errors.Is(err, tc.err) {
				t.Fatalf("errors.Is(%v, the reader error) = false", err)
			}
			var got *callerTypedError
			if tc.err == error(typed) && (!errors.As(err, &got) || got != typed) {
				t.Fatalf("errors.As lost the reader's typed error: %v", err)
			}
			if !strings.Contains(err.Error(), tc.err.Error()) {
				t.Fatalf("text %q lost the reader error text", err.Error())
			}
		})
	}
}

// timeoutTextError is a network timeout (net.Error) with a given text: a
// connection failure since ruling 39 (an unknown error is returned as is).
type timeoutTextError string

func (e timeoutTextError) Error() string   { return string(e) }
func (e timeoutTextError) Timeout() bool   { return true }
func (e timeoutTextError) Temporary() bool { return true }

// A transport error text longer than guard.MaxErrorText is cut at a character
// boundary and ENDS with the visible truncation marker (the one the SDK's tools
// use); an invalid byte becomes U+FFFD; a short text is unchanged.
func TestTransportErrorTextTruncationIsMarked(t *testing.T) {
	long := strings.Repeat("é", 100<<10) // 200 KiB, two bytes per character
	got := TransportErrorCtx(context.Background(), timeoutTextError(long))
	text := got.Error()
	if !strings.HasPrefix(text, "Cannot connect to API: éé") {
		t.Fatalf("text starts %.40q", text)
	}
	if !strings.HasSuffix(text, "characters omitted.]") || !strings.Contains(text, "\n[Output truncated: ") {
		t.Fatalf("a cut text must end with the truncation marker, ends %q", text[len(text)-60:])
	}
	if len(text) > 64<<10+200 {
		t.Fatalf("text is %d bytes", len(text))
	}
	if bad := TransportErrorCtx(context.Background(), timeoutTextError("a\xffb")).Error(); bad != "Cannot connect to API: a�b" {
		t.Fatalf("invalid UTF-8 text = %q", bad)
	}
	if short := TransportErrorCtx(context.Background(), timeoutTextError("boom")).Error(); short != "Cannot connect to API: boom" {
		t.Fatalf("short text = %q", short)
	}
}
