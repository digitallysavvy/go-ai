package workflow

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The budget model for the serializable-input validator (round 116).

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

func r116budgetmodelValidate(v any) adversarial.CallOutcome {
	def := SerializableToolDef{Name: "t", Parameters: map[string]any{"type": "object"}}
	out, err := ValidateSerializableToolInput(def, map[string]any{"x": v})
	return adversarial.CallOutcome{Out: out, Err: err, Rejected: err != nil && strings.Contains(err.Error(), "too large to validate")}
}

func TestR116budgetmodelValidator(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:   "workflow.ValidateSerializableToolInput",
		Covers: []string{"pkg/workflow.ajvViewState.marshaledTooLarge"},
		Class:  adversarial.ClassMarshal,
		// generic containers are memoized (a pure check, linear in the distinct
		// ones); the budget covers the typed values handed to encoding/json
		Weights:   adversarial.Weights{TextShift: 6, GenericMemo: true},
		Positions: []adversarial.Position{{Name: "input.x", Call: r116budgetmodelValidate}},
	}
	adversarial.RunModel(t, a, r116budgetmodelEnv(), adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostMedium)).Report(t, a.Name)
}
