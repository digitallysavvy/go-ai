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
	for _, secret := range [][]byte{{}, nil, []byte(""), []byte("   "), []byte("\n"), []byte(" \t\r\n ")} {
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

// A tool-approval-response chunk whose `approved` is not a real JSON true must
// never record an approval: the UI state keeps it as given, and neither the
// typed snapshot nor the model messages built from it may say approved.
func TestR116sweepfailopenUIApprovalResponseNeedsRealTrue(t *testing.T) {
	for name, approved := range map[string]interface{}{
		"string false": "false", "string true": "true", "zero": float64(0), "one": float64(1), "null": nil, "missing": missingApproved{},
	} {
		chunk := UIMessageChunk{"type": "tool-approval-response", "approvalId": "id-1"}
		if _, skip := approved.(missingApproved); !skip {
			chunk["approved"] = approved
		}
		snapshots, err := sendChunks(t, nil, []UIMessageChunk{
			{"type": "start"}, {"type": "start-step"},
			{"type": "tool-input-available", "toolCallId": "call-1", "toolName": "tool1", "input": map[string]interface{}{"v": "x"}},
			{"type": "tool-approval-request", "approvalId": "id-1", "toolCallId": "call-1"},
			chunk,
		})
		if err != nil {
			t.Logf("%s: stream error (not approved): %v", name, err)
			continue
		}
		part := findToolUIMessagePart(snapshots[len(snapshots)-1], "tool-tool1")
		if part == nil || part.Approval == nil {
			continue
		}
		if part.Approval.Approved != nil && *part.Approval.Approved {
			t.Errorf("%s: recorded as approved", name)
		}
		msgs, err := ConvertToModelMessages(context.Background(), []UIMessage{snapshots[len(snapshots)-1]})
		if err != nil {
			t.Logf("%s: convert error: %v", name, err)
			continue
		}
		for _, m := range msgs {
			for _, p := range m.Content {
				if r, ok := p.(types.ToolApprovalResponseContent); ok && r.Approved {
					t.Errorf("%s: model messages carry an approved response", name)
				}
			}
		}
	}
}

type missingApproved struct{}

// Neighbours of the empty-secret defect: a signature is bound to the secret,
// the approval id, the tool call id, the tool name and the input; a signature
// for one call never verifies for another, with another secret, or with
// altered / malformed signature text. (Secrets are plain []byte options:
// there is no secret provider function to return empty / error / panic.)
func TestR116sweepfailopenApprovalSignatureBinding(t *testing.T) {
	secret := []byte("secret-one")
	input := map[string]interface{}{"path": "/tmp/a", "n": float64(1)}
	sig, err := SignToolApproval(secret, "ap-1", "call-1", "rm", input)
	if err != nil {
		t.Fatal(err)
	}
	type call struct {
		approval, id, name string
		input              interface{}
		secret             []byte
		sig                string
	}
	base := call{"ap-1", "call-1", "rm", input, secret, sig}
	if ok, err := VerifyToolApprovalSignature(base.secret, base.sig, base.approval, base.id, base.name, base.input); !ok || err != nil {
		t.Fatalf("base case = %v, %v", ok, err)
	}
	mut := map[string]func(c call) call{
		"other approval id": func(c call) call { c.approval = "ap-2"; return c },
		"other call id":     func(c call) call { c.id = "call-2"; return c },
		"other tool name":   func(c call) call { c.name = "ls"; return c },
		"other input":       func(c call) call { c.input = map[string]interface{}{"path": "/etc", "n": float64(1)}; return c },
		"extra input key": func(c call) call {
			c.input = map[string]interface{}{"path": "/tmp/a", "n": float64(1), "x": true}
			return c
		},
		"nil input":         func(c call) call { c.input = nil; return c },
		"other secret":      func(c call) call { c.secret = []byte("secret-two"); return c },
		"prefix of secret":  func(c call) call { c.secret = []byte("secret-on"); return c },
		"truncated sig":     func(c call) call { c.sig = c.sig[:len(c.sig)-2]; return c },
		"flipped sig":       func(c call) call { c.sig = "A" + c.sig[1:]; return c },
		"empty sig":         func(c call) call { c.sig = ""; return c },
		"fields shifted":    func(c call) call { c.approval, c.id = "ap-1call-1", ""; return c },
		"newline smuggling": func(c call) call { c.id, c.name = "call-1\nrm", ""; return c },
		"name in id":        func(c call) call { c.id, c.name = "call-1", "rm\n"; return c },
	}
	for name, f := range mut {
		c := f(base)
		ok, err := VerifyToolApprovalSignature(c.secret, c.sig, c.approval, c.id, c.name, c.input)
		if ok && err == nil {
			t.Errorf("%s: verified", name)
		}
	}
}

// The literal-host check stands on its own: with a resolver that answers a
// public address for any name (so the answer check cannot catch it), a host
// that is an unreadable IPv6 literal is still refused.
func TestR116sweepfailopenZonedLiteralRefusedWithoutResolverHelp(t *testing.T) {
	restore := netLookupHost
	defer func() { netLookupHost = restore }()
	netLookupHost = func(string) ([]string, error) { return []string{"8.8.8.8"}, nil }
	for _, u := range []string{"http://[::1%25lo0]/", "http://[fe80::1%25eth0]/", "http://[2001:4860:4860::8888%25eth0]/"} {
		if err := validateDownloadURL(u); err == nil {
			t.Errorf("validateDownloadURL(%q) = nil with a public-answer resolver", u)
		}
	}
}
