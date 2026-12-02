package workflow

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

type r113integTyped struct {
	Items []int `json:"items"`
}

// Round 113 integrator: the typed-subtree budget of the input view counts
// the values the JSON form repeats; a large plain typed value is validated
// as at 489b7b995, a shared ladder still fails closed.
func TestR113integTypedBudgetKeepsLargePlainValues(t *testing.T) {
	def := SerializableToolDef{Name: "t", Parameters: map[string]interface{}{"type": "object"}}
	old := ajvMaxMarshaledValues
	ajvMaxMarshaledValues = 100
	defer func() { ajvMaxMarshaledValues = old }()
	in := map[string]interface{}{"v": r113integTyped{Items: make([]int, 1000)}, "w": &r113integTyped{Items: make([]int, 1000)}}
	if _, err := ValidateSerializableToolInput(def, in); err != nil {
		t.Fatalf("plain typed value of 2,000 values over a budget of 100: %v", err)
	}
	for _, l := range adversarial.Ladders {
		if l.Name == "map" || l.Name == "slice" {
			continue
		}
		_, err := ValidateSerializableToolInput(def, map[string]interface{}{"v": l.Build(30)})
		if err == nil || !strings.Contains(err.Error(), "too large to validate") {
			t.Errorf("%s ladder: err = %v", l.Name, err)
		}
	}
}
