package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The recursive walks over a caller's value end in an error (or cut the
// cycle) when the value contains itself; the subprocess probes in
// r105cyc_test.go show the stack overflow without the guard, these show what
// the caller gets instead.

func TestR105cycSignToolApprovalRejectsSelfReferencingInput(t *testing.T) {
	if _, err := SignToolApproval([]byte("k"), "a", "b", "c", r105cycMap()); !errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("SignToolApproval error = %v, want ErrCycle", err)
	}
	if _, err := VerifyToolApprovalSignature([]byte("k"), "AAAA", "a", "b", "c", r105cycMap()); !errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("VerifyToolApprovalSignature error = %v, want ErrCycle", err)
	}
	// A value shared twice without a cycle still signs, as before.
	shared := map[string]interface{}{"x": 1.0}
	if _, err := SignToolApproval([]byte("k"), "a", "b", "c", map[string]interface{}{"p": shared, "q": shared}); err != nil {
		t.Fatalf("shared value: %v", err)
	}
}

func TestR105cycFingerprintToolsRejectsSelfReferencingSchema(t *testing.T) {
	_, err := hashFingerprintCanonical(r105cycMap())
	if !errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("hashFingerprintCanonical error = %v, want ErrCycle", err)
	}
}

func TestR105cycCloneKeepsTheCyclicMemberAndCopiesTheRest(t *testing.T) {
	in := map[string]interface{}{"keep": map[string]interface{}{"n": 1.0}}
	in["self"] = in
	out := cloneSchemaMap(in)
	if out["self"] == nil {
		t.Fatal("cyclic member dropped")
	}
	kept := out["keep"].(map[string]interface{})
	kept["n"] = 2.0
	if in["keep"].(map[string]interface{})["n"] != 1.0 {
		t.Fatal("the copy shares the original's nested map")
	}
	// Shared, not cyclic: both uses are copied.
	shared := map[string]interface{}{"n": 1.0}
	two := cloneSchemaMap(map[string]interface{}{"a": shared, "b": shared})
	if two["a"].(map[string]interface{})["n"] != 1.0 || two["b"].(map[string]interface{})["n"] != 1.0 {
		t.Fatal("shared value not copied twice")
	}
}

func TestR105cycValidateUIMessagesRejectsSelfReferencingMetadata(t *testing.T) {
	_, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{
		Messages: []UIMessage{{ID: "1", Role: "user", Metadata: r105cycMap2()}},
	})
	if err == nil {
		t.Fatal("expected a validation error")
	}
}

// A pointer cycle in a field that encoding/json skips (a back pointer tagged
// `json:"-"`) is not a cycle of the message's JSON: the message validates as it
// did before the guard.
func TestR105cycValidateUIMessagesAllowsABackPointerJSONSkips(t *testing.T) {
	type meta struct {
		Parent *meta `json:"-"`
		Name   string
	}
	m := &meta{Name: "m"}
	m.Parent = m
	_, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{
		Messages: []UIMessage{{ID: "1", Role: "user", Metadata: m, Parts: []UIMessagePart{&TextUIPart{Text: "hi"}}}},
	})
	if err != nil {
		t.Fatalf("a back pointer JSON does not write rejected the message: %v", err)
	}
}
