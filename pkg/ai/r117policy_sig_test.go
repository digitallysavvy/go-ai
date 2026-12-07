package ai

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"strings"
	"testing"
)

// Signature matrix: every secret spelling x every identity field replayed.
// A signature verifies only for the exact (secret, approval id, call id, tool,
// input) it was made for; an empty or whitespace-only secret neither signs nor
// verifies (no forgeable signature exists).
func TestR117policySignatureMatrix(t *testing.T) {
	bad := [][]byte{nil, {}, []byte(" "), []byte("\t"), []byte("\n"), []byte(" "), []byte(" \r\n\t "), []byte(" "), []byte("\u0085")}
	for _, s := range bad {
		if sig, err := SignToolApproval(s, "a", "c", "t", map[string]any{"x": 1}); err == nil || sig != "" {
			t.Errorf("secret %q signed", s)
		}
		// a signature made under a real key must not verify under a blank one
		real, _ := SignToolApproval([]byte("k"), "a", "c", "t", map[string]any{"x": 1})
		if ok, err := VerifyToolApprovalSignature(s, real, "a", "c", "t", map[string]any{"x": 1}); ok || err == nil {
			t.Errorf("secret %q verified (ok=%v err=%v)", s, ok, err)
		}
		// the HMAC under the blank key (what an attacker computes) must not verify
		for _, forged := range []string{"", "AAAA", strings.Repeat("A", 43)} {
			if ok, _ := VerifyToolApprovalSignature(s, forged, "a", "c", "t", nil); ok {
				t.Errorf("secret %q accepted forged %q", s, forged)
			}
		}
	}
	good := [][]byte{[]byte(" k "), []byte("\x00")}
	ids := []string{"a", "", "a\n", "c"}
	calls := []string{"c", "", "c\n", "a"}
	tools := []string{"t", "", "t\n"}
	inputs := []any{map[string]any{"x": 1}, map[string]any{"x": "1"}, nil, map[string]any{"x": 1, "y": nil}}
	for _, k := range good {
		for ai, a := range ids {
			for ci, c := range calls {
				for ti, tl := range tools {
					for ii, in := range inputs {
						sig, err := SignToolApproval(k, a, c, tl, in)
						if err != nil {
							t.Fatal(err)
						}
						for ai2, a2 := range ids {
							for ci2, c2 := range calls {
								for ti2, t2 := range tools {
									for ii2, in2 := range inputs {
										ok, err := VerifyToolApprovalSignature(k, sig, a2, c2, t2, in2)
										same := ai == ai2 && ci == ci2 && ti == ti2 && ii == ii2
										if err != nil {
											t.Fatal(err)
										}
										if ok != same {
											t.Fatalf("sign(%q,%q,%q,%d) verify(%q,%q,%q,%d) = %v", a, c, tl, ii, a2, c2, t2, ii2, ok)
										}
									}
								}
							}
						}
						// other key never verifies
						if ok, _ := VerifyToolApprovalSignature(append([]byte("z"), k...), sig, a, c, tl, in); ok {
							t.Fatal("other key verified")
						}
					}
				}
			}
		}
	}
}

// A static approval entry is shared by every call: resolving it must not write
// to it (an empty status is read as not-applicable on a copy).
func TestR117policyStaticApprovalEntryIsNotWritten(t *testing.T) {
	entry := &ToolApprovalResult{}
	call := types.ToolCall{ID: "c", ToolName: "t"}
	for _, cfg := range []interface{}{map[string]interface{}{"t": entry}, map[string]types.ToolApprovalValue{"t": entry}} {
		r, err := resolveToolApproval(context.Background(), call, nil, nil, nil, nil, cfg)
		if err != nil || r.Status != ToolApprovalStatusNotApplicable {
			t.Fatalf("%T: %v %v", cfg, r, err)
		}
		if entry.Status != "" {
			t.Fatalf("%T: the configured entry was written: %q", cfg, entry.Status)
		}
	}
}
