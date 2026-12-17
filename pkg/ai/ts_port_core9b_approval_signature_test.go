package ai

import (
	"encoding/base64"
	"testing"
)

// tool-approval-signature.test.ts, remaining cases. Base params as in TS:
// approval-1 / call-1 / deleteFile / {path: /tmp/cache}.

func tsp9bSigInput() map[string]interface{} { return map[string]interface{}{"path": "/tmp/cache"} }

// tsp9bSignLegacy mirrors the TS signLegacy helper: HMAC over the pre-JSON
// newline-joined payload.
func tsp9bSignLegacy(t *testing.T, approvalID, toolCallID, toolName string, input interface{}) string {
	t.Helper()
	digest, err := hashCanonical(input)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmacSHA256(tsp9SigSecret, []byte(approvalID+"\n"+toolCallID+"\n"+toolName+"\n"+digest))
	return base64.RawURLEncoding.EncodeToString(mac)
}

func TestTSPortCore9b_SignatureRejectsTampering(t *testing.T) {
	signature, err := SignToolApproval(tsp9SigSecret, "approval-1", "call-1", "deleteFile", tsp9bSigInput())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name                             string
		secret                           []byte
		approvalID, toolCallID, toolName string
		input                            interface{}
	}{
		// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should reject when the approvalId is tampered
		{"approvalId", tsp9SigSecret, "tampered-id", "call-1", "deleteFile", tsp9bSigInput()},
		// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should reject when the toolCallId is tampered
		{"toolCallId", tsp9SigSecret, "approval-1", "tampered-call", "deleteFile", tsp9bSigInput()},
		// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should reject when the toolName is tampered
		{"toolName", tsp9SigSecret, "approval-1", "call-1", "readFile", tsp9bSigInput()},
		// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should reject when the input is tampered
		{"input", tsp9SigSecret, "approval-1", "call-1", "deleteFile", map[string]interface{}{"path": "/app/.env"}},
		// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should reject when verified with a different secret
		{"secret", []byte("different-secret"), "approval-1", "call-1", "deleteFile", tsp9bSigInput()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			valid, err := VerifyToolApprovalSignature(tc.secret, signature, tc.approvalID, tc.toolCallID, tc.toolName, tc.input)
			if err != nil || valid {
				t.Fatalf("valid = %v, err = %v; want false, nil", valid, err)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should produce the same signature for equivalent inputs with different key order
func TestTSPortCore9b_SignatureKeyOrderIndependent(t *testing.T) {
	// Go maps have no key order, so the two inputs are structs whose JSON
	// field order differs: {path, mode} and {mode, path}.
	type pathFirst struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
	}
	type modeFirst struct {
		Mode string `json:"mode"`
		Path string `json:"path"`
	}
	a := pathFirst{Path: "/tmp/cache", Mode: "delete"}
	b := modeFirst{Mode: "delete", Path: "/tmp/cache"}
	sig1, err1 := SignToolApproval(tsp9SigSecret, "approval-1", "call-1", "deleteFile", a)
	sig2, err2 := SignToolApproval(tsp9SigSecret, "approval-1", "call-1", "deleteFile", b)
	if err1 != nil || err2 != nil || sig1 != sig2 {
		t.Fatalf("sig1 = %q (%v), sig2 = %q (%v); want equal", sig1, err1, sig2, err2)
	}
}

// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should not collide across the %s delimiter
func TestTSPortCore9b_SignatureNoCollisionAcrossDelimiters(t *testing.T) {
	input := map[string]interface{}{"path": "/tmp/target"}
	for _, tc := range []struct{ label, delim string }{
		{"newline", "\n"}, {"carriage return", "\r"}, {"tab", "\t"},
		{"null byte", "\x00"}, {"json quote", `"`}, {"json backslash", `\`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			signature, err := SignToolApproval(tsp9SigSecret, "approval-1", "call-1", "alpha"+tc.delim+"beta", input)
			if err != nil {
				t.Fatal(err)
			}
			valid, err := VerifyToolApprovalSignature(tsp9SigSecret, signature, "approval-1", "call-1"+tc.delim+"alpha", "beta", input)
			if err != nil || valid {
				t.Fatalf("retupled valid = %v, err = %v; want false", valid, err)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should still verify a legacy newline-format signature when no field contains a newline
func TestTSPortCore9b_SignatureLegacyFormatVerifies(t *testing.T) {
	legacy := tsp9bSignLegacy(t, "approval-1", "call-1", "deleteFile", tsp9bSigInput())
	valid, err := VerifyToolApprovalSignature(tsp9SigSecret, legacy, "approval-1", "call-1", "deleteFile", tsp9bSigInput())
	if err != nil || !valid {
		t.Fatalf("valid = %v, err = %v; want true", valid, err)
	}
}

// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should not accept a legacy signature through the retupling collision
func TestTSPortCore9b_SignatureLegacyRetuplingRejected(t *testing.T) {
	input := map[string]interface{}{"path": "/tmp/target"}
	legacy := tsp9bSignLegacy(t, "approval-1", "call-1", "searchDocs\ndeleteFile", input)
	valid, err := VerifyToolApprovalSignature(tsp9SigSecret, legacy, "approval-1", "call-1\nsearchDocs", "deleteFile", input)
	if err != nil || valid {
		t.Fatalf("valid = %v, err = %v; want false", valid, err)
	}
}
