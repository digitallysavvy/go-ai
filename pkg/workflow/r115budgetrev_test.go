package workflow

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// Round 115 review: the validator memoizes generic containers (linear in the
// distinct ones, no budget) and budgets the typed subtrees json writes.
func TestR115budgetrevValidatorMatrix(t *testing.T) {
	def := SerializableToolDef{Name: "t", Parameters: map[string]any{"type": "object"}}
	for _, c := range adversarial.RevCases() {
		_, err := ValidateSerializableToolInput(def, map[string]any{"x": c.Build()})
		typedLadder := strings.HasPrefix(c.Name, "typed") && !c.Accept || c.Name == "mixed40"
		if (err != nil) != typedLadder {
			t.Errorf("%s: err = %v, want rejected %v", c.Name, err, typedLadder)
		}
	}
}
