package vercel

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// lookupFailure is TS `Object.assign(new Error('Sandbox lookup failed'), { cause })`.
type lookupFailure struct{ cause error }

func (e *lookupFailure) Error() string { return "Sandbox lookup failed" }
func (e *lookupFailure) Unwrap() error { return e.cause }

// TS: packages/sandbox-vercel/src/vercel-legacy-sandbox-provider.test.ts :: createVercelSandbox (create from scratch) > reports nested OIDC credential failures as sandbox authentication
func TestTSVercelLegacyReportsNestedOIDCCredentialFailuresAsSandboxAuthentication(t *testing.T) {
	// The TS sandbox lookup rejects with an error whose cause is the OIDC
	// context error; the provider classifies it through withAuthError (both
	// ResumeSession and CreateSession call it on every failure). Go cannot
	// make the HTTP lookup itself fail with a typed cause, so the lookup
	// failure is the wrapper error given to withAuthError directly.
	oidc := newVercelOIDCContextError(errors.New("Could not resolve local OIDC"))
	lookup := &lookupFailure{cause: oidc}
	got := withAuthError(lookup)
	var authErr *harness.SandboxAuthenticationError
	if !errors.As(got, &authErr) {
		t.Fatalf("withAuthError = %T %v, want a sandbox authentication error", got, got)
	}
	if authErr.SandboxProviderID != "vercel-sandbox" {
		t.Errorf("provider id = %q", authErr.SandboxProviderID)
	}
	if cause := errors.Unwrap(authErr); cause != error(lookup) {
		t.Errorf("cause = %v, want the lookup failure itself", cause)
	}
	// an unrelated failure passes through unchanged
	other := errors.New("Sandbox service unavailable")
	if withAuthError(other) != other {
		t.Error("unrelated failure was wrapped")
	}
}
