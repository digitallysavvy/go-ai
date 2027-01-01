package providerutils

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// The budget model for StringifyWithBigIntAndCycles: a plain tree is never
// rejected, sharing never changes the text, a value that repeats shared
// containers past the budget is rejected after bounded work.
func TestBudgetModelStringifyWithBigIntAndCycles(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name: "providerutils.StringifyWithBigIntAndCycles",
		Covers: []string{
			"pkg/providerutils.StringifyWithBigIntAndCycles",
			"pkg/providerutils.bigIntCycleWalker.walk",
			"pkg/providerutils.bigIntCycleWalker.asIs",
			"pkg/providerutils.bigIntCycleWalker.descend",
			"pkg/providerutils.bigIntCycleWalker.remembered",
			"pkg/providerutils.bigIntCycleWalker.reuse",
		},
		Class:   adversarial.ClassMarshal,
		Weights: adversarial.DefaultWeights,
		Positions: []adversarial.Position{{Name: "value", Call: func(v any) adversarial.CallOutcome {
			out, err := StringifyWithBigIntAndCycles(v)
			return adversarial.CallOutcome{Out: out, Err: err, Rejected: errors.Is(err, jsonstr.ErrSharedValueTooLarge)}
		}}},
	}
	cfg := adversarial.StandardConfig(a.Class, adversarial.CostMedium)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}
