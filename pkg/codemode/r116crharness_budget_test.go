package codemode

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// marshalJSCompatible (host tool output): the budget check before the
// conversion and the encoding (round 116 crharness).
func TestR116crharnessBudgetMarshalJSCompatible(t *testing.T) {
	env := adversarial.Env{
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
	a := adversarial.BudgetAdapter{
		Name:     "codemode.marshalJSCompatible",
		Covers:   []string{"pkg/codemode.marshalJSCompatible"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.DefaultWeights,
		UnitsOff: true,
		Positions: []adversarial.Position{{Name: "output", Call: func(v any) adversarial.CallOutcome {
			_, err := marshalJSCompatible(v)
			return adversarial.CallOutcome{Err: err, Rejected: err != nil && strings.Contains(err.Error(), "is too large")}
		}}},
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostMedium)
	adversarial.RunModel(t, a, env, cfg).Report(t, a.Name)
}
