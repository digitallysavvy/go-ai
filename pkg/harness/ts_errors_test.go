package harness

import (
	"errors"
	"testing"
)

// Ports of TS errors/harness-capability-unsupported-error.test.ts and
// agent/get-harness-error-message.test.ts. Go idiom: isInstance is the
// Is*/errors.As helper; `undefined` harnessId is the empty string.

// TS: packages/harness/src/errors/harness-capability-unsupported-error.test.ts :: HarnessCapabilityUnsupportedError > is a HarnessError
func TestTSCapabilityUnsupportedErrorIsAHarnessError(t *testing.T) {
	err := NewCapabilityUnsupportedError("Harness does not support manual compaction", "", nil)
	if !IsHarnessError(err) || !IsCapabilityUnsupportedError(err) {
		t.Fatal("must be both a HarnessError and a CapabilityUnsupportedError")
	}
}

// TS: packages/harness/src/errors/harness-capability-unsupported-error.test.ts :: HarnessCapabilityUnsupportedError > preserves the supplied message and harnessId
func TestTSCapabilityUnsupportedErrorPreservesMessageAndHarnessID(t *testing.T) {
	err := NewCapabilityUnsupportedError("Claude Code does not support tool approvals", "claude-code", nil)
	if err.Message != "Claude Code does not support tool approvals" || err.HarnessID != "claude-code" {
		t.Fatalf("message=%q harnessId=%q", err.Message, err.HarnessID)
	}
}

// TS: packages/harness/src/errors/harness-capability-unsupported-error.test.ts :: HarnessCapabilityUnsupportedError > preserves cause
func TestTSCapabilityUnsupportedErrorPreservesCause(t *testing.T) {
	cause := errors.New("inner")
	err := NewCapabilityUnsupportedError("sandbox cannot spawn", "", cause)
	if err.Cause != cause || !errors.Is(err, cause) {
		t.Fatalf("Cause = %v", err.Cause)
	}
}

// TS: packages/harness/src/errors/harness-capability-unsupported-error.test.ts :: HarnessCapabilityUnsupportedError > isInstance returns false for unrelated errors
func TestTSCapabilityUnsupportedErrorIsInstanceFalseForUnrelatedErrors(t *testing.T) {
	if IsCapabilityUnsupportedError(errors.New("x")) || IsCapabilityUnsupportedError(nil) {
		t.Fatal("unrelated errors and nil must not match")
	}
}

// TS: packages/harness/src/agent/get-harness-error-message.test.ts :: getHarnessErrorMessage > preserves reviewed harness error messages
func TestTSGetHarnessErrorMessagePreservesReviewedHarnessErrors(t *testing.T) {
	for _, err := range []error{
		NewHarnessError("Invalid harness state.", nil),
		NewCapabilityUnsupportedError("This capability is unavailable.", "", nil),
		NewSandboxAuthenticationError("Configure sandbox credentials.", "test", nil),
	} {
		if got := GetHarnessErrorMessage(err); got != err.Error() {
			t.Errorf("GetHarnessErrorMessage(%T) = %q, want %q", err, got, err.Error())
		}
	}
}

// TS: packages/harness/src/agent/get-harness-error-message.test.ts :: getHarnessErrorMessage > masks unknown errors
func TestTSGetHarnessErrorMessageMasksUnknownErrors(t *testing.T) {
	if got := GetHarnessErrorMessage(errors.New("secret details")); got != "An error occurred." {
		t.Fatalf("got %q", got)
	}
}

// TS: packages/harness/src/agent/get-harness-error-message.test.ts :: getHarnessErrorMessage > masks unreviewed HarnessError subclasses
func TestTSGetHarnessErrorMessageMasksUnreviewedHarnessErrorSubclasses(t *testing.T) {
	unreviewed := &HarnessError{Name: "AI_UnknownHarnessError", Message: "unreviewed details"}
	if got := GetHarnessErrorMessage(unreviewed); got != "An error occurred." {
		t.Fatalf("got %q", got)
	}
}

// TS: packages/harness/src/errors/harness-sandbox-authentication-error.test.ts :: HarnessSandboxAuthenticationError > is a HarnessError
func TestTSSandboxAuthenticationErrorIsAHarnessError(t *testing.T) {
	err := NewSandboxAuthenticationError("Sandbox authentication failed", "test-sandbox", nil)
	if !IsHarnessError(err) || !IsSandboxAuthenticationError(err) {
		t.Fatal("must be both a HarnessError and a SandboxAuthenticationError")
	}
}

// TS: packages/harness/src/errors/harness-sandbox-authentication-error.test.ts :: HarnessSandboxAuthenticationError > preserves the supplied message and sandboxProviderId
func TestTSSandboxAuthenticationErrorPreservesMessageAndProviderID(t *testing.T) {
	err := NewSandboxAuthenticationError("Set a sandbox API key", "test-sandbox", nil)
	if err.Error() != "Set a sandbox API key" || err.SandboxProviderID != "test-sandbox" {
		t.Fatalf("message=%q providerId=%q", err.Error(), err.SandboxProviderID)
	}
}

// TS: packages/harness/src/errors/harness-sandbox-authentication-error.test.ts :: HarnessSandboxAuthenticationError > preserves cause
func TestTSSandboxAuthenticationErrorPreservesCause(t *testing.T) {
	cause := errors.New("inner")
	err := NewSandboxAuthenticationError("Sandbox authentication failed", "test-sandbox", cause)
	if err.Cause != cause || !errors.Is(err, cause) {
		t.Fatalf("Cause = %v", err.Cause)
	}
}

// TS: packages/harness/src/errors/harness-sandbox-authentication-error.test.ts :: HarnessSandboxAuthenticationError > isInstance returns false for unrelated errors
func TestTSSandboxAuthenticationErrorIsInstanceFalseForUnrelatedErrors(t *testing.T) {
	if IsSandboxAuthenticationError(errors.New("x")) || IsSandboxAuthenticationError(nil) {
		t.Fatal("unrelated errors and nil must not match")
	}
}
