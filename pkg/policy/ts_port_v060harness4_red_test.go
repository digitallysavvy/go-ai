//go:build tsportred

package policy

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// RED (needs an owner decision): TS reads a null or undefined OPA result as
// not-applicable (no opinion). Go denies it ("policy returned no result",
// normalize.go and TestNormalizeOPADecision): a mistyped path or an unloaded
// policy must not let a call run. Go has no null/undefined split, so one nil
// stands for both TS cases.

// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > fallthrough > treats null as not-applicable
func TestTSPortH4NormalizeOPADecisionNullIsNotApplicable(t *testing.T) {
	if got := NormalizeOPADecision(nil); got != (PolicyDecision{Type: types.ToolApprovalStatusNotApplicable}) {
		t.Errorf("NormalizeOPADecision(nil) = %+v, want not-applicable", got)
	}
}

// TS: packages/policy-opa/src/opa/normalize-opa-decision.test.ts :: normalizeOpaDecision > fallthrough > treats undefined as not-applicable
func TestTSPortH4NormalizeOPADecisionUndefinedIsNotApplicable(t *testing.T) {
	var undefined any
	if got := NormalizeOPADecision(undefined); got != (PolicyDecision{Type: types.ToolApprovalStatusNotApplicable}) {
		t.Errorf("NormalizeOPADecision(undefined) = %+v, want not-applicable", got)
	}
}
