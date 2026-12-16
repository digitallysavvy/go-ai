package parallel

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// selfWrap is an error whose Unwrap returns itself: a cycle no bounded walk
// may follow forever.
type selfWrap struct{}

func (e *selfWrap) Error() string { return "self-wrapping transport error" }
func (e *selfWrap) Unwrap() error { return e }

func TestParallelHTTPErrorFindsTheStatusErrorThroughWrapping(t *testing.T) {
	status := &internalhttp.HTTPStatusError{
		StatusCode: 400,
		Headers:    http.Header{"X-Request-Id": {"abc"}},
		Body:       []byte(`{"error":{"message":"bad question","extra":1}}`),
	}
	got := parallelHTTPError(fmt.Errorf("send: %w", status))
	var pe *providererrors.ProviderError
	if !errors.As(got, &pe) {
		t.Fatalf("got %T (%v), want a ProviderError", got, got)
	}
	if pe.StatusCode != 400 || pe.Message != "bad question" || pe.ResponseHeaders["x-request-id"] != "abc" {
		t.Fatalf("got status=%d message=%q headers=%v", pe.StatusCode, pe.Message, pe.ResponseHeaders)
	}
}

func TestParallelHTTPErrorLeavesOtherErrorsAlone(t *testing.T) {
	plain := errors.New("connection reset")
	if got := parallelHTTPError(plain); got != plain {
		t.Fatalf("got %v, want the error itself", got)
	}
}

func TestParallelHTTPErrorReturnsOnACyclicError(t *testing.T) {
	cyc := &selfWrap{}
	if got := parallelHTTPError(cyc); got != error(cyc) {
		t.Fatalf("got %v, want the cyclic error itself", got)
	}
}
