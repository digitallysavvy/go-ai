package workflow

import (
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r115budget: the validator's issues (text, paths, order), the input view and
// the defaulted value of every corpus input are those of 8c5fdb72b.
func TestR115budgetCorpusMatchesRound113(t *testing.T) {
	var lines []string
	for seed := int64(0); seed < adversarial.CorpusSeeds; seed++ {
		schema, value := adversarial.CorpusSchema(seed)
		issues := strings.Join(collectActionableErrors(value, schema, nil, ""), "|")
		view, _, verr := ajvInputView(value)
		def := SerializableToolDef{Name: "t", InputSchema: schema}
		out, msg, err := validateSerializableInput(def, value)
		generic := strings.Join(collectActionableErrors(adversarial.Corpus(seed), schema, nil, ""), "|")
		lines = append(lines, fmt.Sprintf("%d issues %q view %s validate %s %q generic %q", seed, issues,
			adversarial.CorpusDigest(view, verr), adversarial.CorpusDigest(out, err), msg, generic))
	}
	adversarial.CorpusGolden(t, "r115budget_workflow.golden", lines)
}
