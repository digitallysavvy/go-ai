package provider

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r115budget: SerializableConfig of every corpus value is that of 8c5fdb72b.
func TestR115budgetCorpusMatchesRound113(t *testing.T) {
	var lines []string
	for seed := int64(0); seed < adversarial.CorpusSeeds; seed++ {
		v := adversarial.Corpus(seed)
		a := SerializableConfig(map[string]interface{}{"c": v, "model": "m"})
		b := SerializableConfig(v.(map[string]interface{}))
		p := adversarial.CorpusPlain(seed)
		c := SerializableConfig(map[string]interface{}{"c": p, "model": "m"})
		d := SerializableConfig(p.(map[string]interface{}))
		lines = append(lines, fmt.Sprintf("%d wrapped %s root %s plain %s plainroot %s", seed,
			adversarial.CorpusDigestEscapedUTF8(a, nil), adversarial.CorpusDigestEscapedUTF8(b, nil), adversarial.CorpusDigestEscapedUTF8(c, nil), adversarial.CorpusDigestEscapedUTF8(d, nil)))
	}
	adversarial.CorpusGolden(t, "r115budget_provider.golden", lines)
}
