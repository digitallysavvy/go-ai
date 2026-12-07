package moonshot

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The budget model for the MFJS normalizer's copy (round 116).

func r116budgetmodelEnv() adversarial.Env {
	return adversarial.Env{
		SetStepBound: cycleguard.SetStepBoundForTest,
		IsStepBound:  cycleguard.IsStepBound,
		SetLimit:     cycleguard.SetWorkLimitForTest,
		Track: func() func() []adversarial.BudgetView {
			stop := cycleguard.TrackBudgetsForTest()
			return func() []adversarial.BudgetView {
				var out []adversarial.BudgetView
				for _, b := range stop() {
					out = append(out, b)
				}
				return out
			}
		},
	}
}

func r116budgetmodelMFJS(v any) adversarial.CallOutcome {
	out, err := NormalizeJSONSchemaForMFJS(map[string]any{"type": "object", "x-extra": v})
	return adversarial.CallOutcome{Out: out, Err: err, Rejected: err != nil && strings.Contains(err.Error(), "repeats shared subschemas")}
}

func TestR116budgetmodelMFJS(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:   "moonshot.NormalizeJSONSchemaForMFJS",
		Covers: []string{"pkg/providers/moonshot.mfjsOrdered", "pkg/providers/moonshot.NormalizeJSONSchemaForMFJS"},
		Class:  adversarial.ClassJSON,
		// the copy counts the values it copies; the text of a string is shared, not copied
		Weights:   adversarial.Weights{},
		Ordered:   true,
		Extra:     func(*adversarial.Recipe) int { return 2 }, // the root map and its "type" value
		Positions: []adversarial.Position{{Name: "schema.x-extra", Call: r116budgetmodelMFJS}},
	}
	adversarial.RunModel(t, a, r116budgetmodelEnv(), adversarial.StandardConfig(adversarial.ClassJSON, adversarial.CostMedium)).Report(t, a.Name)
}
