package ai

import (
	"bytes"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// Round 113 integrator: the canonical encoders' output budget fails closed
// only for a value that repeats shared containers. A plain value larger than
// the budget (a 300 MB tool input without sharing at the real budget) is
// encoded in full and byte-identical to the unbudgeted text, as at 489b7b995.
func TestR113integCanonicalBudgetKeepsLargePlainValues(t *testing.T) {
	plain := map[string]interface{}{}
	for i := 0; i < 500; i++ {
		plain[strings.Repeat("k", 1+i%7)+string(rune('a'+i%26))+strings.Repeat("v", i%5)+string(rune('A'+i/26))] = strings.Repeat("x", 50)
	}
	wantText, err := canonicalJSON(plain)
	if err != nil {
		t.Fatal(err)
	}
	wantHash, err := hashFingerprintCanonical(plain)
	if err != nil {
		t.Fatal(err)
	}
	oldBytes, oldRepeats := maxCanonicalJSONBytes, maxCanonicalRepeats
	maxCanonicalJSONBytes, maxCanonicalRepeats = 1<<12, 1<<8
	defer func() { maxCanonicalJSONBytes, maxCanonicalRepeats = oldBytes, oldRepeats }()
	if len(wantText) <= maxCanonicalJSONBytes {
		t.Fatalf("fixture too small: %d bytes", len(wantText))
	}
	got, err := canonicalJSON(plain)
	if err != nil || !bytes.Equal(got, wantText) {
		t.Fatalf("plain value past the budget: err %v, equal %v", err, bytes.Equal(got, wantText))
	}
	if h, err := hashFingerprintCanonical(plain); err != nil || h != wantHash {
		t.Fatalf("plain fingerprint past the budget: %q, %v", h, err)
	}
	l := adversarial.LadderMap(30)
	if _, err := canonicalJSON(l); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("ladder: %v", err)
	}
	if _, err := hashFingerprintCanonical(l); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("ladder fingerprint: %v", err)
	}
}
