package policy

import (
	"testing"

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

// A slice without capacity has no identity in Go: the language spec says
// pointers to distinct zero-size variables may or may not be equal, so the
// address of a zero-capacity slice cannot tell two responses apart. Such a call
// is evaluated once, without the earlier-call pass (the documented limit).
func TestR100carryaZeroCapacitySliceIsEvaluatedOnce(t *testing.T) {
	client := &portcarryClient{fn: func(string, any) (any, error) { return map[string]any{"decision": "allow"}, nil }}
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	for _, messages := range [][]types.Message{nil, {}, make([]types.Message, 0)} {
		before := len(client.calls)
		portcarryApprove(approve, portcarryCharge("c1", 1), messages)
		portcarryApprove(approve, portcarryCharge("c2", 1), messages)
		if got := len(client.calls) - before; got != 2 {
			t.Fatalf("evaluations = %d, want 2 (one each, no earlier-call pass)", got)
		}
	}
}
