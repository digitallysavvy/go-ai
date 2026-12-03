package ai

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep (class: a guard answers "allow" for an input it does not
// recognise).

// A host literal the IP parser cannot read (a zoned IPv6 address) and a DNS
// answer that is not an IP must be refused, never skipped.
func TestR116sweepfailopenDownloadURLRefusesUnreadableAddress(t *testing.T) {
	for _, u := range []string{
		"http://[::1%25lo0]/",
		"http://[fe80::1%25eth0]/x",
		"http://[fd00:ec2::254%25eth0]/",
		"http://[2001:4860:4860::8888%25eth0]/", // public address with a zone: still unreadable
	} {
		if err := validateDownloadURL(u); err == nil {
			t.Errorf("validateDownloadURL(%q) = nil, want a refusal", u)
		}
	}

	restore := netLookupHost
	defer func() { netLookupHost = restore }()
	for _, answer := range []string{"fe80::1%eth0", "not-an-ip", ""} {
		netLookupHost = func(string) ([]string, error) { return []string{"8.8.8.8", answer}, nil }
		if err := validateDownloadURL("http://rebind.example/x"); err == nil {
			t.Errorf("DNS answer %q was skipped, want a refusal", answer)
		}
	}
	netLookupHost = func(string) ([]string, error) { return []string{"8.8.8.8"}, nil }
	if err := validateDownloadURL("http://ok.example/x"); err != nil {
		t.Errorf("public address refused: %v", err)
	}
}

// An empty signing secret is a key anyone knows: signing and verifying with it
// must fail (TS: WebCrypto rejects a zero-length HMAC key).
func TestR116sweepfailopenEmptyApprovalSecret(t *testing.T) {
	for _, secret := range [][]byte{{}, nil, []byte("")} {
		if sig, err := SignToolApproval(secret, "a", "c", "t", map[string]interface{}{"x": 1}); err == nil {
			t.Errorf("SignToolApproval(%#v) = %q, nil; want an error", secret, sig)
		}
		forged := forgeEmptyKeySignature(t)
		ok, err := VerifyToolApprovalSignature(secret, forged, "a", "c", "t", map[string]interface{}{"x": 1})
		if ok || err == nil {
			t.Errorf("VerifyToolApprovalSignature(%#v, forged) = %v, %v; want false and an error", secret, ok, err)
		}
	}
	// a real secret still round-trips
	sig, err := SignToolApproval([]byte("k"), "a", "c", "t", 1)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyToolApprovalSignature([]byte("k"), sig, "a", "c", "t", 1); !ok || err != nil {
		t.Fatalf("round trip = %v, %v", ok, err)
	}
}

func forgeEmptyKeySignature(t *testing.T) string {
	t.Helper()
	digest, err := hashCanonical(map[string]interface{}{"x": 1})
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(hmacSHA256(nil, buildToolApprovalPayload("a", "c", "t", digest)))
}

// A typed nil per-tool approval value is not "no approval needed": it is not
// configured, so the tool's own setting still applies (like an untyped nil),
// and a value type the resolver does not know is a denial.
func TestR116sweepfailopenTypedNilPerToolApproval(t *testing.T) {
	tool := types.Tool{Name: "rm", NeedsApproval: true}
	call := types.ToolCall{ID: "c1", ToolName: "rm", Arguments: map[string]interface{}{}}
	for name, entry := range map[string]interface{}{
		"untyped nil":                   nil,
		"typed nil *ToolApprovalResult": (*types.ToolApprovalResult)(nil),
	} {
		res, err := resolveToolApproval(context.Background(), call, []types.Tool{tool}, nil, nil, nil,
			map[string]interface{}{"rm": entry})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.Status != types.ToolApprovalStatusUserApproval {
			t.Errorf("%s: status = %q, want %q (the tool's own NeedsApproval)", name, res.Status, types.ToolApprovalStatusUserApproval)
		}
	}
	if got := normalizeToolApprovalResult(42); got.Status != types.ToolApprovalStatusDenied {
		t.Errorf("normalizeToolApprovalResult(int) = %q, want denied", got.Status)
	}
}
