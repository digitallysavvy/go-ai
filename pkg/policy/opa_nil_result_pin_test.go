package policy

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Documented difference (fail closed): TS reads a null or undefined OPA result
// as not-applicable (no opinion). Go denies it: a mistyped query path or an
// unloaded policy must not let a call run. Go has one nil for both TS cases.
func TestNormalizeOPADecisionNilResultDenies(t *testing.T) {
	want := PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: "policy returned no result"}
	var undefined any
	for name, in := range map[string]any{"null": nil, "undefined": undefined} {
		if got := NormalizeOPADecision(in); got != want {
			t.Errorf("%s: NormalizeOPADecision = %+v, want %+v", name, got, want)
		}
	}
}
