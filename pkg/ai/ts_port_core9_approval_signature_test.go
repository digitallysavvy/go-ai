package ai

import "testing"

// tool-approval-signature.test.ts. Go idiom: secret is []byte, verify returns
// (bool, error), input is any JSON-shaped value.

var tsp9SigSecret = []byte("test-secret-key-for-hmac-signing")

// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should produce a valid signature that verifies
func TestTSPortCore9_SignatureVerifies(t *testing.T) {
	input := map[string]interface{}{"path": "/tmp/cache"}
	signature, err := SignToolApproval(tsp9SigSecret, "approval-1", "call-1", "deleteFile", input)
	if err != nil || len(signature) == 0 {
		t.Fatalf("signature = %q, err = %v", signature, err)
	}
	valid, err := VerifyToolApprovalSignature(tsp9SigSecret, signature, "approval-1", "call-1", "deleteFile", input)
	if err != nil || !valid {
		t.Fatalf("valid = %v, err = %v", valid, err)
	}
}

// TS: packages/ai/src/generate-text/tool-approval-signature.test.ts :: signToolApproval + verifyToolApprovalSignature > should not collide when a newline in toolName is retupled into toolCallId
func TestTSPortCore9_SignatureNoCollisionNewlineRetupled(t *testing.T) {
	input := map[string]interface{}{"path": "/tmp/target"}
	signature, err := SignToolApproval(tsp9SigSecret, "approval-1", "call-1", "searchDocs\ndeleteFile", input)
	if err != nil {
		t.Fatal(err)
	}
	if valid, err := VerifyToolApprovalSignature(tsp9SigSecret, signature, "approval-1", "call-1\nsearchDocs", "deleteFile", input); err != nil || valid {
		t.Fatalf("retupled tuple verified = %v, err = %v", valid, err)
	}
	retupledSignature, err := SignToolApproval(tsp9SigSecret, "approval-1", "call-1\nsearchDocs", "deleteFile", input)
	if err != nil {
		t.Fatal(err)
	}
	if signature == retupledSignature {
		t.Fatal("the two tuples produced the same signature")
	}
	if valid, err := VerifyToolApprovalSignature(tsp9SigSecret, signature, "approval-1", "call-1", "searchDocs\ndeleteFile", input); err != nil || !valid {
		t.Fatalf("own tuple verified = %v, err = %v", valid, err)
	}
	if valid, err := VerifyToolApprovalSignature(tsp9SigSecret, retupledSignature, "approval-1", "call-1\nsearchDocs", "deleteFile", input); err != nil || !valid {
		t.Fatalf("retupled own tuple verified = %v, err = %v", valid, err)
	}
}
