package gateway

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ported from packages/gateway/src/errors/as-gateway-error.test.ts. Go's
// asGatewayError is Provider.handleErrorWithContext(ctx, err): the caller's
// context carries the AbortSignal, and an APICallError is a
// providererrors.ProviderError. JS-only inputs: the undici `code` property
// (UND_ERR_*) becomes a net.Error that reports Timeout(); a non-Error
// object, null and undefined cannot be passed as a Go error (nil means "no
// error", and handleErrorWithContext(nil) returns nil).

func tsgwAsErr(t *testing.T, ctx context.Context, err error) error {
	t.Helper()
	p := tsgwNew(t, Config{APIKey: "k"}, &tsgwTransport{})
	return p.handleErrorWithContext(ctx, err)
}

type tsgwTimeoutNetErr struct{ msg string }

func (e tsgwTimeoutNetErr) Error() string   { return e.msg }
func (e tsgwTimeoutNetErr) Timeout() bool   { return true }
func (e tsgwTimeoutNetErr) Temporary() bool { return false }

var _ net.Error = tsgwTimeoutNetErr{}

func tsgwCanceled(name string) (context.Context, context.CancelFunc, error) {
	if name == "TimeoutError" {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		return ctx, cancel, context.DeadlineExceeded
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx, cancel, context.Canceled
}

// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > caller cancellation > should rethrow a %s DOMException unchanged
func TestTSPortAsGatewayErrorCancellationDOMException(t *testing.T) {
	for _, name := range []string{"AbortError", "TimeoutError"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel, e := tsgwCanceled(name)
			defer cancel()
			if got := tsgwAsErr(t, ctx, e); got != e {
				t.Fatalf("got %T %v, want the same error value %v", got, got, e)
			}
		})
	}
}

// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > caller cancellation > should rethrow an Error named %s unchanged
func TestTSPortAsGatewayErrorCancellationNamedError(t *testing.T) {
	t.Run("AbortError", func(t *testing.T) {
		// Go has no `name`: an error that wraps context.Canceled is the error "named" AbortError.
		e := fmt.Errorf("Request cancelled: %w", context.Canceled)
		if got := tsgwAsErr(t, context.Background(), e); got != e {
			t.Fatalf("got %T %v, want the same error value %v", got, got, e)
		}
	})
	t.Run("TimeoutError", func(t *testing.T) {
		// A wrapped context.DeadlineExceeded while the caller's context is live is a transport timeout in Go
		// (GatewayTimeoutError, documented in isGatewayCallerCancellation), so the caller's context is the one whose
		// deadline passed, as for AbortSignal.timeout in TS.
		ctx, cancel, _ := tsgwCanceled("TimeoutError")
		defer cancel()
		e := fmt.Errorf("Request cancelled: %w", context.DeadlineExceeded)
		if got := tsgwAsErr(t, ctx, e); got != e {
			t.Fatalf("got %T %v, want the same error value %v", got, got, e)
		}
	})
}

func TestTSPortAsGatewayErrorTimeouts(t *testing.T) {
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > timeout error detection > should detect error with UND_ERR_HEADERS_TIMEOUT code
	t.Run("headers timeout", func(t *testing.T) {
		got := tsgwAsErr(t, context.Background(), tsgwTimeoutNetErr{"Request timeout"})
		var te *gatewayerrors.GatewayTimeoutError
		if !errors.As(got, &te) || !strings.Contains(got.Error(), "Request timeout") {
			t.Fatalf("got %T %v", got, got)
		}
	})
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > timeout error detection > should detect error with UND_ERR_BODY_TIMEOUT code
	t.Run("body timeout", func(t *testing.T) {
		var te *gatewayerrors.GatewayTimeoutError
		if got := tsgwAsErr(t, context.Background(), tsgwTimeoutNetErr{"Body timeout"}); !errors.As(got, &te) {
			t.Fatalf("got %T %v", got, got)
		}
	})
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > timeout error detection > should detect error with UND_ERR_CONNECT_TIMEOUT code
	t.Run("connect timeout", func(t *testing.T) {
		var te *gatewayerrors.GatewayTimeoutError
		e := &net.OpError{Op: "dial", Net: "tcp", Err: tsgwTimeoutNetErr{"Connect timeout"}}
		if got := tsgwAsErr(t, context.Background(), e); !errors.As(got, &te) {
			t.Fatalf("got %T %v", got, got)
		}
	})
}

func TestTSPortAsGatewayErrorNonTimeout(t *testing.T) {
	notTimeout := func(t *testing.T, e error) error {
		t.Helper()
		got := tsgwAsErr(t, context.Background(), e)
		var te *gatewayerrors.GatewayTimeoutError
		var re *gatewayerrors.GatewayResponseError
		if errors.As(got, &te) || !errors.As(got, &re) {
			t.Fatalf("got %T %v, want a GatewayResponseError that is not a timeout", got, got)
		}
		return got
	}
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > non-timeout errors > should not treat network errors as timeout errors
	t.Run("network errors", func(t *testing.T) {
		got := notTimeout(t, errors.New("Network error"))
		if !strings.Contains(got.Error(), "Gateway request failed: Network error") {
			t.Fatalf("message = %q", got.Error())
		}
	})
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > non-timeout errors > should not treat connection errors as timeout errors
	t.Run("connection errors", func(t *testing.T) {
		_ = notTimeout(t, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED})
	})
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > non-timeout errors > should pass through existing GatewayError instances
	t.Run("existing GatewayError instances", func(t *testing.T) {
		existing := gatewayerrors.CreateTimeoutError("existing timeout", nil)
		if got := tsgwAsErr(t, context.Background(), existing); got != error(existing) {
			t.Fatalf("got %T %v, want the same instance", got, got)
		}
	})
}

func TestTSPortAsGatewayErrorProperties(t *testing.T) {
	timeoutErr := func(msg string) error { return tsgwTimeoutNetErr{msg} }
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > error properties > should preserve the original error as cause
	t.Run("original error as cause", func(t *testing.T) {
		orig := timeoutErr("timeout error")
		got := tsgwAsErr(t, context.Background(), orig)
		if errors.Unwrap(got) != orig {
			t.Fatalf("cause = %v, want %v", errors.Unwrap(got), orig)
		}
	})
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > error properties > should set correct status code for timeout errors
	t.Run("status code 408", func(t *testing.T) {
		var te *gatewayerrors.GatewayTimeoutError
		got := tsgwAsErr(t, context.Background(), timeoutErr("timeout"))
		if !errors.As(got, &te) || te.GetStatusCode() != 408 {
			t.Fatalf("got %T %v", got, got)
		}
	})
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > error properties > should have correct error type
	t.Run("error type", func(t *testing.T) {
		var te *gatewayerrors.GatewayTimeoutError
		got := tsgwAsErr(t, context.Background(), timeoutErr("timeout"))
		if !errors.As(got, &te) || te.GetType() != "timeout_error" {
			t.Fatalf("got %T %v", got, got)
		}
	})
}

func TestTSPortAsGatewayErrorAPICallError(t *testing.T) {
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > APICallError with timeout cause > should detect timeout when APICallError has UND_ERR_HEADERS_TIMEOUT in cause
	t.Run("timeout cause", func(t *testing.T) {
		api := &providererrors.ProviderError{Provider: "gateway", Message: "Cannot connect to API: Request timeout", Cause: tsgwTimeoutNetErr{"Request timeout"}}
		got := tsgwAsErr(t, context.Background(), api)
		var te *gatewayerrors.GatewayTimeoutError
		if !errors.As(got, &te) || !strings.Contains(got.Error(), "Gateway request timed out") {
			t.Fatalf("got %T %v", got, got)
		}
	})
	// TS: packages/gateway/src/errors/as-gateway-error.test.ts :: asGatewayError > APICallError with timeout cause > should not treat APICallError as timeout if cause is not timeout-related
	t.Run("non-timeout cause", func(t *testing.T) {
		api := &providererrors.ProviderError{Provider: "gateway", StatusCode: 500, Message: "Cannot connect to API: Network connection failed",
			Cause: errors.New("Network connection failed"), ResponseBody: `{"error":{"message":"Internal error","type":"internal_error"}}`}
		got := tsgwAsErr(t, context.Background(), api)
		var te *gatewayerrors.GatewayTimeoutError
		if errors.As(got, &te) {
			t.Fatalf("got a timeout error: %v", got)
		}
	})
}
