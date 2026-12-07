package jsonstr

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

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

func r116budgetmodelMarshalOmittingCall(v any) adversarial.CallOutcome {
	out, err := StdMarshalOmittingUnsupported(v)
	return adversarial.CallOutcome{Out: string(out), Err: err, Rejected: errors.Is(err, ErrSharedValueTooLarge)}
}

func TestR116budgetmodelMarshalOmitting(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:      "jsonstr.StdMarshalOmittingUnsupported",
		Covers:    []string{"pkg/providerutils/jsonstr.marshalOmitting"},
		Class:     adversarial.ClassMarshal,
		Weights:   adversarial.DefaultWeights,
		Positions: []adversarial.Position{{Name: "value", Call: r116budgetmodelMarshalOmittingCall}},
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostLight)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}
