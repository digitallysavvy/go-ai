package moonshot

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r115budget: the MFJS normalization of every corpus schema is that of
// 8c5fdb72b (the generic corpus values too: they are mostly errors).
func TestR115budgetCorpusMatchesRound113(t *testing.T) {
	var lines []string
	for seed := int64(0); seed < adversarial.CorpusSeeds; seed++ {
		schema, _ := adversarial.CorpusSchema(seed)
		out, err := NormalizeJSONSchemaForMFJS(schema)
		out2, err2 := NormalizeJSONSchemaForMFJS(adversarial.Corpus(seed))
		lines = append(lines, fmt.Sprintf("%d schema %s generic %s", seed, adversarial.CorpusDigest(out, err), adversarial.CorpusDigest(out2, err2)))
	}
	adversarial.CorpusGolden(t, "r115budget_moonshot.golden", lines)
}
