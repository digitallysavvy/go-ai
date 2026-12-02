package acp

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r115budget: rejectCyclicSettings of every corpus value is that of 8c5fdb72b.
func TestR115budgetCorpusMatchesRound113(t *testing.T) {
	var lines []string
	for seed := int64(0); seed < adversarial.CorpusSeeds; seed++ {
		v := adversarial.Corpus(seed)
		err := rejectCyclicSettings(Settings{MCPServers: map[string]any{"s": v}})
		err2 := rejectCyclicSettings(Settings{SessionMeta: v.(map[string]any)})
		lines = append(lines, fmt.Sprintf("%d mcp %s meta %s", seed, adversarial.CorpusDigest(nil, err), adversarial.CorpusDigest(nil, err2)))
	}
	adversarial.CorpusGolden(t, "r115budget_acp.golden", lines)
}
