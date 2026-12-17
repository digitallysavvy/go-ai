package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

type p8RoundTrip func(*http.Request) (*http.Response, error)

func (f p8RoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// p8Body returns prefix, then err (or, with onRead set, calls it first).
type p8Body struct {
	prefix string
	err    error
	onRead func()
	sent   bool
}

func (b *p8Body) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, b.prefix), nil
	}
	if b.onRead != nil {
		b.onRead()
	}
	return 0, b.err
}
func (b *p8Body) Close() error { return nil }

// p8cyclic is an error whose Unwrap chain loops back to itself.
type p8cyclic struct{ self error }

func (e *p8cyclic) Error() string { return "cyclic read failure" }
func (e *p8cyclic) Unwrap() error { return e.self }

func p8Do(ctx context.Context, status int, body io.ReadCloser, maxBytes int64) (*Response, error) {
	c := NewClient(Config{
		BaseURL:          "http://api.example.invalid",
		MaxResponseBytes: maxBytes,
		HTTPClient: &http.Client{Transport: p8RoundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"X-Request-Id": {"req_1"}}, Body: body, Request: r}, nil
		})},
	})
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/v1/x", Body: map[string]interface{}{"a": 1}})
}

func p8SuccessFailure(t *testing.T, err error) *providererrors.ProviderError {
	t.Helper()
	pe, ok := err.(*providererrors.ProviderError)
	if !ok || pe.Message != providererrors.FailedToProcessSuccessfulResponseMessage {
		t.Fatalf("err = %T %v, want the %q APICallError", err, err, providererrors.FailedToProcessSuccessfulResponseMessage)
	}
	if pe.StatusCode != 200 {
		t.Fatalf("StatusCode = %d, want 200", pe.StatusCode)
	}
	if pe.ResponseHeaders["x-request-id"] != "req_1" {
		t.Fatalf("ResponseHeaders = %v", pe.ResponseHeaders)
	}
	return pe
}

// A 2xx body that breaks partway on the non-streaming path is TS postToApi's
// "Failed to process successful response" APICallError (status 200, the
// response headers, the read error as cause), retryable when the cause is a
// network failure (TS handleFetchError findNetworkError), not a DownloadError.
func TestP8DoSuccessBodyReadFailure(t *testing.T) {
	t.Run("cut short is retryable", func(t *testing.T) {
		_, err := p8Do(context.Background(), 200, &p8Body{prefix: `{"a":`, err: io.ErrUnexpectedEOF}, 0)
		pe := p8SuccessFailure(t, err)
		if !pe.IsRetryable() || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("retryable = %v, cause = %v", pe.IsRetryable(), pe.Cause)
		}
		var dl *providererrors.DownloadError
		if errors.As(err, &dl) {
			t.Fatal("a DownloadError is still in the chain")
		}
	})
	t.Run("idle timeout is retryable", func(t *testing.T) {
		idle := &fileutil.BodyIdleTimeoutError{Idle: 300 * time.Second}
		_, err := p8Do(context.Background(), 200, &p8Body{prefix: "{", err: idle}, 0)
		pe := p8SuccessFailure(t, err)
		var got *fileutil.BodyIdleTimeoutError
		if !pe.IsRetryable() || !errors.As(err, &got) || got != idle || !errors.Is(err, providererrors.ErrBodyIdleTimeout) {
			t.Fatalf("retryable = %v, cause = %v", pe.IsRetryable(), pe.Cause)
		}
	})
	t.Run("other read error is not retryable", func(t *testing.T) {
		boom := errors.New("boom")
		_, err := p8Do(context.Background(), 201, &p8Body{prefix: "{", err: boom}, 0)
		pe, ok := err.(*providererrors.ProviderError)
		if !ok || pe.Message != providererrors.FailedToProcessSuccessfulResponseMessage || pe.StatusCode != 201 {
			t.Fatalf("err = %T %v", err, err)
		}
		if pe.IsRetryable() || !errors.Is(err, boom) {
			t.Fatalf("retryable = %v, cause = %v", pe.IsRetryable(), pe.Cause)
		}
	})
	t.Run("caller cancel is not wrapped", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		_, err := p8Do(ctx, 200, &p8Body{prefix: "{", err: context.Canceled, onRead: cancel}, 0)
		if !errors.Is(err, context.Canceled) || providererrors.IsProviderError(err) {
			t.Fatalf("err = %T %v, want the caller's cancel unwrapped", err, err)
		}
		var dl *providererrors.DownloadError
		if errors.As(err, &dl) {
			t.Fatalf("err = %T %v, want the caller's cancel unwrapped", err, err)
		}
	})
	t.Run("caller deadline is not wrapped", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Hour))
		defer cancel()
		_, err := p8Do(ctx, 200, &p8Body{prefix: "{", err: context.DeadlineExceeded}, 0)
		if !errors.Is(err, context.DeadlineExceeded) || providererrors.IsProviderError(err) || p8IsDownloadError(err) {
			t.Fatalf("err = %T %v, want the deadline unwrapped", err, err)
		}
	})
	t.Run("already the APICallError is not wrapped twice", func(t *testing.T) {
		inner := SuccessfulResponseFailure(&http.Response{StatusCode: 200}, io.ErrUnexpectedEOF)
		_, err := p8Do(context.Background(), 200, &p8Body{prefix: "{", err: inner}, 0)
		if err != error(inner) {
			t.Fatalf("err = %T %v, want the inner APICallError as is", err, err)
		}
	})
	t.Run("cyclic chain is bounded and not retryable", func(t *testing.T) {
		cyc := &p8cyclic{}
		cyc.self = cyc
		done := make(chan error, 1)
		go func() {
			_, err := p8Do(context.Background(), 200, &p8Body{prefix: "{", err: cyc}, 0)
			done <- err
		}()
		select {
		case err := <-done:
			if pe := p8SuccessFailure(t, err); pe.IsRetryable() {
				t.Fatal("a cyclic chain must not be retryable")
			}
		case <-time.After(30 * time.Second): // watchdog
			t.Fatal("Do did not return on a cyclic read error")
		}
	})
	t.Run("size limit stays a non-retryable DownloadError", func(t *testing.T) {
		_, err := p8Do(context.Background(), 200, io.NopCloser(strings.NewReader(strings.Repeat("x", 64))), 8)
		var dl *providererrors.DownloadError
		if !errors.As(err, &dl) || !strings.Contains(dl.Error(), "exceeded maximum size") || providererrors.IsProviderError(err) {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	t.Run("ordinary body is unchanged", func(t *testing.T) {
		resp, err := p8Do(context.Background(), 200, io.NopCloser(strings.NewReader(`{"ok":true}`)), 0)
		if err != nil || string(resp.Body) != `{"ok":true}` || resp.StatusCode != 200 {
			t.Fatalf("resp = %+v, err = %v", resp, err)
		}
	})
}

func p8IsDownloadError(err error) bool {
	var dl *providererrors.DownloadError
	return errors.As(err, &dl)
}

// A provider error handler keeps that APICallError as is (TS postToApi
// rethrows an APICallError): NoResponseError returns it unchanged.
func TestP8NoResponseErrorKeepsSuccessfulResponseFailure(t *testing.T) {
	_, err := p8Do(context.Background(), 200, &p8Body{prefix: "{", err: io.ErrUnexpectedEOF}, 0)
	got, ok := NoResponseError(err)
	if !ok || got != err {
		t.Fatalf("NoResponseError(%v) = %v, %v", err, got, ok)
	}
	if _, ok := NoResponseError(errors.New("other")); ok {
		t.Fatal("an ordinary error is not kept")
	}
}

// A non-2xx body that breaks while it is read is TS postToApi's APICallError
// "Failed to process error response" (status, response headers, the read
// error as cause), retryable by its status (ruling 5).
func TestDoErrorResponseBodyReadFailure(t *testing.T) {
	check := func(t *testing.T, err error, status int, retryable bool) {
		t.Helper()
		pe, ok := err.(*providererrors.ProviderError)
		if !ok || pe.Message != providererrors.FailedToProcessErrorResponseMessage {
			t.Fatalf("err = %T %v, want the %q APICallError", err, err, providererrors.FailedToProcessErrorResponseMessage)
		}
		if pe.StatusCode != status || pe.ResponseHeaders["x-request-id"] != "req_1" || pe.IsRetryable() != retryable {
			t.Fatalf("status %d headers %v retryable %v", pe.StatusCode, pe.ResponseHeaders, pe.IsRetryable())
		}
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal("the read error is not the cause")
		}
		if got, ok := NoResponseError(err); !ok || got != err {
			t.Fatal("NoResponseError must return it as is")
		}
	}
	t.Run("500 is retryable", func(t *testing.T) {
		_, err := p8Do(context.Background(), 500, &p8Body{prefix: "{", err: io.ErrUnexpectedEOF}, 0)
		check(t, err, 500, true)
	})
	t.Run("400 is not retryable", func(t *testing.T) {
		_, err := p8Do(context.Background(), 400, &p8Body{prefix: "{", err: io.ErrUnexpectedEOF}, 0)
		check(t, err, 400, false)
	})
	t.Run("a cancel stays unwrapped", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		_, err := p8Do(ctx, 500, &p8Body{prefix: "{", err: context.Canceled, onRead: cancel}, 0)
		if !errors.Is(err, context.Canceled) || providererrors.IsProviderError(err) {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	t.Run("a stream error response", func(t *testing.T) {
		c := NewClient(Config{
			BaseURL: "http://api.example.invalid",
			HTTPClient: &http.Client{Transport: p8RoundTrip(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 503, Header: http.Header{"X-Request-Id": {"req_1"}}, Body: &p8Body{prefix: "{", err: io.ErrUnexpectedEOF}, Request: r}, nil
			})},
		})
		_, err := c.DoStream(context.Background(), Request{Method: http.MethodPost, Path: "/v1/x", Body: map[string]interface{}{"a": 1}})
		check(t, err, 503, true)
	})
}
