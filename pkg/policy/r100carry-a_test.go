package policy

import (
	"testing"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS keys its WeakMap by the messages array, and an empty array has an
// identity. A Go empty slice with capacity does too (its backing array), so
// the earlier-call pass applies to it.
func TestR100carryaEmptySliceWithCapacityKeepsResponseIdentity(t *testing.T) {
	client := &portcarryClient{fn: func(string, any) (any, error) { return map[string]any{"decision": "allow"}, nil }}
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	messages := make([]types.Message, 0, 4)
	portcarryApprove(approve, portcarryCharge("c1", 1), messages)
	portcarryApprove(approve, portcarryCharge("c2", 1), messages)
	// First call: one evaluation. Second call: as passed, then with c1 appended.
	if len(client.calls) != 3 {
		t.Fatalf("evaluations = %d, want 3", len(client.calls))
	}
	if got := client.messages(2); len(got) != 1 || got[0].Role != types.RoleAssistant {
		t.Fatalf("second pass messages = %+v, want the earlier call appended", got)
	}
	// A different empty slice is another response: evaluated without it.
	other := make([]types.Message, 0, 4)
	portcarryApprove(approve, portcarryCharge("c3", 1), other)
	if len(client.calls) != 4 {
		t.Fatalf("evaluations = %d, want 4 (a new response has no earlier calls)", len(client.calls))
	}
}

// A slice without capacity has no identity in Go: every zero-size allocation
// shares one address, so two unrelated empty slices cannot be told apart.
// That is why such a call is evaluated once (the documented limit).
func TestR100carryaZeroCapacitySlicesShareOneAddress(t *testing.T) {
	a, b := []types.Message{}, make([]types.Message, 0)
	if unsafe.SliceData(a) != unsafe.SliceData(b) {
		t.Fatal("zero-size slices no longer share an address: give them an identity like the ones with capacity")
	}
	client := &portcarryClient{fn: func(string, any) (any, error) { return map[string]any{"decision": "allow"}, nil }}
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	portcarryApprove(approve, portcarryCharge("c1", 1), a)
	portcarryApprove(approve, portcarryCharge("c2", 1), a)
	if len(client.calls) != 2 {
		t.Fatalf("evaluations = %d, want 2 (one each, no earlier-call pass)", len(client.calls))
	}
}
