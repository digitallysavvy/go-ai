package ai

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r115budget: the canonical text and the fingerprint hash of every corpus
// value (random shared DAGs, far below the budget) are those of 8c5fdb72b.
func TestR115budgetCorpusMatchesRound113(t *testing.T) {
	var lines []string
	for seed := int64(0); seed < adversarial.CorpusSeeds; seed++ {
		v := adversarial.Corpus(seed)
		text, err := canonicalJSON(v)
		h, err2 := hashFingerprintCanonical(v)
		lines = append(lines, fmt.Sprintf("%d canonical %s fingerprint %s", seed,
			adversarial.CorpusDigest(string(text), err), adversarial.CorpusDigest(h, err2)))
	}
	adversarial.CorpusGolden(t, "r115budget_ai.golden", lines)
}
