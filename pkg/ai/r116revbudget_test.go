package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// A plain tree holds no shared container, whatever it contains and in
// whatever order: a typed slice of more values than the budget that follows 110,000 other values is
// still a plain tree.
func TestR116revbudgetPlainTypedTreeAfterOtherWorkAccepted(t *testing.T) {
	old := maxCanonicalWork
	maxCanonicalWork = 300_000
	defer func() { maxCanonicalWork = old }()
	typed := make([]int, 400_000) // one unit each: more than the (lowered) budget
	for i := range typed {
		typed[i] = i
	}
	for name, v := range map[string]any{
		"typed first":  []any{typed, adversarial.PlainTree(10_000)},
		"typed second": []any{adversarial.PlainTree(10_000), typed},
	} {
		if _, err := canonicalJSON(v); err != nil {
			t.Errorf("%s: canonicalJSON: %v", name, err)
		}
		if _, err := hashFingerprintCanonical(v); err != nil {
			t.Errorf("%s: fingerprint: %v", name, err)
		}
	}
}
