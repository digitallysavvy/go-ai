package providerutils

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Units (round 117, was UnitsOff): each entry point runs several budgeted
// passes over the value (the JSONExceeds pre-pass, the cleaner, the encoder,
// and one nested Budget for every Marshaler output it decodes and counts again:
// up to 38 Budgets for one recipe), so the SUM the budgets record is not the
// model's Units. The FIRST Budget is the pre-pass that decides, and it records
// exactly Units (+1 for the wrapper map): UnitsPer checks that (see
// r117budgetFirstPassUnits). The later passes run on a tree the cleaner has
// rewritten (zero pointers and nils dropped, Marshaler output decoded), so
// their totals are not a function of Units; r117budget_units_test.go proves that
// by a direct test and bounds them. P1 (a plain tree is
// never rejected), P2 (sharing never changes the output), P3 (the band), P4
// (a rejection is bounded) and P5 (ladders) are all checked.
//
// The budget model (round 116) for the budgeted entry points of this package:
// CheckOptionCycle, NormalizeOptionsJSON(Checked) and StringifyOrderedErr
// reject a value that repeats shared containers past the work budget and
// accept every plain tree.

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

// r116budgetmodelRun runs the model at cost Medium (these entry points copy
// the value): the Light space is 184,000 recipes and takes 2 to 3 minutes per
// entry point, too long for the shard it runs in.
func r116budgetmodelRun(t *testing.T, a adversarial.BudgetAdapter) {
	t.Helper()
	cfg := adversarial.StandardConfig(a.Class, adversarial.CostMedium)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}

func r116budgetmodelTooLarge(err error) bool {
	return err != nil && strings.Contains(err.Error(), "is too large")
}

func TestR116budgetmodelCheckOptionCycle(t *testing.T) {
	r116budgetmodelRun(t, adversarial.BudgetAdapter{
		Name:    "providerutils.CheckOptionCycle",
		Covers:  []string{"pkg/providerutils.CheckOptionCycle"},
		Class:   adversarial.ClassTyped,
		Weights: adversarial.DefaultWeights,
		// a verdict only: the check returns no copy
		Equal:    func(a, b adversarial.CallOutcome) bool { return a.Rejected == b.Rejected },
		UnitsPer: r117budgetFirstPassUnits(0), // the value is the argument
		Positions: []adversarial.Position{{Name: "value", Call: func(v any) adversarial.CallOutcome {
			err := CheckOptionCycle("p", v)
			return adversarial.CallOutcome{Err: err, Rejected: r116budgetmodelTooLarge(err)}
		}}},
	})
}

func TestR116budgetmodelNormalizeOptionsJSON(t *testing.T) {
	r116budgetmodelRun(t, adversarial.BudgetAdapter{
		Name:     "providerutils.NormalizeOptionsJSON",
		Covers:   []string{"pkg/providerutils.NormalizeOptionsJSON"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.DefaultWeights,
		UnitsPer: r117budgetFirstPassUnits(1), // the value sits in a one-key map
		Positions: []adversarial.Position{{Name: "value", Call: func(v any) adversarial.CallOutcome {
			in := map[string]any{"v": v}
			out := NormalizeOptionsJSON(in)
			// too large: the very input map comes back; an accepted value is a decoded copy
			rej := reflect.ValueOf(out).Pointer() == reflect.ValueOf(in).Pointer()
			var err error
			if rej {
				err = errors.New("returned unchanged: too large") // the model compares results only when there is no error
			}
			return adversarial.CallOutcome{Out: out, Err: err, Rejected: rej}
		}}},
	})
}

func TestR116budgetmodelNormalizeOptionsJSONChecked(t *testing.T) {
	r116budgetmodelRun(t, adversarial.BudgetAdapter{
		Name:     "providerutils.NormalizeOptionsJSONChecked",
		Covers:   []string{"pkg/providerutils.NormalizeOptionsJSONChecked"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.DefaultWeights,
		UnitsPer: r117budgetFirstPassUnits(1), // the value sits in a one-key map
		Positions: []adversarial.Position{{Name: "value", Call: func(v any) adversarial.CallOutcome {
			out, err := NormalizeOptionsJSONChecked(map[string]any{"v": v})
			return adversarial.CallOutcome{Out: out, Err: err, Rejected: r116budgetmodelTooLarge(err)}
		}}},
	})
}

func TestR116budgetmodelStringifyOrderedErr(t *testing.T) {
	r116budgetmodelRun(t, adversarial.BudgetAdapter{
		Name:     "providerutils.StringifyOrderedErr",
		Covers:   []string{"pkg/providerutils.StringifyOrderedErr"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.DefaultWeights,
		UnitsPer: r117budgetFirstPassUnits(1), // the value sits in a one-key map
		Positions: []adversarial.Position{{Name: "value", Call: func(v any) adversarial.CallOutcome {
			out, err := StringifyOrderedErr(map[string]any{"v": v}, nil)
			return adversarial.CallOutcome{Out: out, Err: err, Rejected: r116budgetmodelTooLarge(err)}
		}}},
	})
}
