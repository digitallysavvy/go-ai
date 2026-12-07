package policy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR102integOPAHTTPStatusIsTypedAndStillDenies: an OPA non-2xx is a typed
// API error (status, headers, body), the approval still fails closed, and the
// reason the model sees keeps the plain message (TS error.message).
func TestR102integOPAHTTPStatusIsTypedAndStillDenies(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Opa", "1")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("nope"))
	}))
	defer server.Close()
	client := HTTPPolicyClient(server.URL)

	_, err := client.Evaluate(context.Background(), "p", nil)
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T %v, want *ProviderError", err, err)
	}
	if pe.StatusCode != http.StatusForbidden || pe.ResponseBody != "nope" || pe.ResponseHeader("x-opa") != "1" {
		t.Fatalf("status=%d body=%q header=%q", pe.StatusCode, pe.ResponseBody, pe.ResponseHeader("x-opa"))
	}
	if pe.Message != "OPA HTTP status 403: nope" {
		t.Fatalf("message = %q", pe.Message)
	}
	if pe.IsRetryable() {
		t.Fatal("403 must not be retryable")
	}

	// Negative case (security): a failing policy backend is a denial, never
	// an approval or not-applicable.
	d := NewOPAPolicy(client, OPAPolicyOptions{Path: "p"}).decide(map[string]any{"tool": "x"})
	if d.Type != types.ToolApprovalStatusDenied {
		t.Fatalf("decision = %+v, want denied", d)
	}
	if d.Reason != "policy evaluation failed: OPA HTTP status 403: nope" {
		t.Fatalf("reason = %q", d.Reason)
	}
}

// TestR102integOPAErrorMessageOtherErrorsUnchanged: only a *ProviderError is
// reduced to its message; other errors keep Error().
func TestR102integOPAErrorMessageOtherErrorsUnchanged(t *testing.T) {
	t.Parallel()
	wrapped := errors.Join(errors.New("a"), &providererrors.ProviderError{Provider: "opa", Message: "m"})
	if got := errorMessage(wrapped); got != wrapped.Error() {
		t.Fatalf("errorMessage(joined) = %q, want %q", got, wrapped.Error())
	}
	if got := errorMessage(errors.New("plain")); got != "plain" {
		t.Fatalf("errorMessage(plain) = %q", got)
	}
	var nilPE *providererrors.ProviderError
	if got := errorMessage(nilPE); got != "<nil>" {
		t.Fatalf("errorMessage(nil *ProviderError) = %q", got)
	}
}
