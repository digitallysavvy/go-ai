package ai

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// The decision JSON checks visit a shared container once. The count is the
// number of finished containers they recorded: k+1 for a ladder of k levels.
func TestR113dagDecisionJSONChecksVisitASharedDAGOncePerNode(t *testing.T) {
	for _, build := range []func(int) any{
		func(k int) any { return adversarial.LadderMap(k) },
		func(k int) any { return adversarial.LadderSlice(k) },
	} {
		v := build(26) // 2^26 paths: a walk per path would not end
		anc := map[decisionJSONRef]bool{}
		if !serializableDecisionJSON(v, anc) {
			t.Fatal("ladder reported not serializable")
		}
		if len(anc) != 27 {
			t.Fatalf("recorded %d finished containers, want 27", len(anc))
		}
		done := map[decisionJSONRef]bool{}
		if !isJSONCompatible(v, done) {
			t.Fatal("ladder reported not JSON compatible")
		}
		if len(done) != 27 {
			t.Fatalf("recorded %d finished containers, want 27", len(done))
		}
	}
	// A NaN below a shared container is still found, and a cycle still is one.
	bad := map[string]any{"v": nanForR113dag()}
	var v any = bad
	for i := 0; i < 30; i++ {
		v = map[string]any{"a": v, "b": v}
	}
	if serializableDecisionJSON(v, map[decisionJSONRef]bool{}) || isJSONCompatible(v) {
		t.Fatal("NaN not found")
	}
	m := map[string]any{}
	m["self"] = m
	if serializableDecisionJSON(m, map[decisionJSONRef]bool{}) {
		t.Fatal("cycle accepted")
	}
}

func nanForR113dag() float64 { z := 0.0; return z / z }

// The canonical encoders fail closed past the output budget instead of
// growing a buffer for a value that repeats shared containers.
func TestR113dagCanonicalJSONFailsClosedPastTheBudget(t *testing.T) {
	old := maxCanonicalWork
	maxCanonicalWork = 1 << 10
	defer func() { maxCanonicalWork = old }()
	l := adversarial.LadderMap(40)
	if _, err := canonicalJSON(l); err == nil || !strings.Contains(err.Error(), "repeats shared containers") {
		t.Fatalf("canonicalJSON: %v", err)
	}
	if _, err := hashFingerprintCanonical(l); err == nil || !strings.Contains(err.Error(), "repeats shared containers") {
		t.Fatalf("hashFingerprintCanonical: %v", err)
	}
	if _, err := canonicalJSON(adversarial.LadderMap(4)); err != nil {
		t.Fatalf("small ladder: %v", err)
	}
}
