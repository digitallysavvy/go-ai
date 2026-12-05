package telemetry

import (
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Budget models of the two telemetry walkers with a size limit of their own.

func r116crcoreEnv() adversarial.Env {
	return adversarial.Env{
		SetStepBound: cycleguard.SetStepBoundForTest,
		IsStepBound:  cycleguard.IsStepBound,
		SetLimit: func(limit int) func() {
			// partialView's own limit is far below WorkLimit: the sentinel
			// makes its budget take the injected limit too
			prev := partialWorkLimit
			partialWorkLimit = cycleguard.WorkLimit
			restore := cycleguard.SetWorkLimitForTest(limit)
			return func() { restore(); partialWorkLimit = prev }
		},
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

func r116crcorePartialCall(v any) adversarial.CallOutcome {
	enc, lossy, ok := partialView(v)
	// a value past the budget (or a member replaced) is "rejected": the marker
	// stands in for it, which the model reads as an error of its own
	if !ok || lossy {
		return adversarial.CallOutcome{Err: errors.New("replaced by the redaction marker"), Rejected: true}
	}
	return adversarial.CallOutcome{Out: string(enc)}
}

func r116crcoreKindsCall(v any) adversarial.CallOutcome {
	_, _, ok := walkKinds(reflect.ValueOf(v), func(rv reflect.Value) (reflect.Value, bool, bool) { return rv, false, false })
	return adversarial.CallOutcome{Rejected: !ok}
}

func TestR116crcoreBudgetModelPartialView(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:     "telemetry.partialView",
		Covers:   []string{"pkg/telemetry.partialView", "pkg/telemetry.partialWalk.leaf", "pkg/telemetry.partialWalk.write"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.Weights{},
		UnitsOff: true,
		Kinds: []adversarial.RK{adversarial.RkPtr, adversarial.RkBox, adversarial.RkArr, adversarial.RkEmbed, adversarial.RkEmbedPtr, adversarial.RkMap, adversarial.RkSlice, adversarial.RkTSlice, adversarial.RkTMap,
			adversarial.RkBacking, adversarial.RkWindow,
			adversarial.RkStr, adversarial.RkFloat, adversarial.RkBool, adversarial.RkNull, adversarial.RkNilMap, adversarial.RkEmptyMap,
			adversarial.RkNilSlice, adversarial.RkEmptySlice, adversarial.RkEmptyTMap},
		MaxStr:    65,
		Skip:      adversarial.NoLongStrings,
		Ordered:   false,
		Positions: []adversarial.Position{{Name: "value", Call: r116crcorePartialCall}},
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostLight)
	cfg.Limits = []int{8, 64, 1000}
	adversarial.RunModel(t, a, r116crcoreEnv(), cfg).Report(t, a.Name)
}

func TestR116crcoreBudgetModelWalkKinds(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:     "telemetry.walkKinds",
		Covers:   []string{"pkg/telemetry.walkKinds", "pkg/telemetry.kindWalk.walk"},
		Class:    adversarial.ClassTyped,
		Weights:  adversarial.Weights{},
		UnitsOff: true,
		Kinds: []adversarial.RK{adversarial.RkMap, adversarial.RkSlice, adversarial.RkPtr, adversarial.RkTSlice, adversarial.RkTMap,
			adversarial.RkBox, adversarial.RkArr, adversarial.RkBacking, adversarial.RkWindow,
			adversarial.RkStr, adversarial.RkFloat, adversarial.RkBool, adversarial.RkNull, adversarial.RkNilMap, adversarial.RkEmptyMap,
			adversarial.RkNilSlice, adversarial.RkEmptySlice, adversarial.RkEmptyTMap,
			adversarial.RkBoxMaps, adversarial.RkBoxSmall, adversarial.RkBoxPtrs, adversarial.RkBoxNE,
			adversarial.RkBoxNil, adversarial.RkBoxFree, adversarial.RkEmbed, adversarial.RkEmbedPtr},
		MaxStr:    65,
		Skip:      adversarial.NoLongStrings,
		Positions: []adversarial.Position{{Name: "value", Call: r116crcoreKindsCall}},
	}
	cfg := adversarial.StandardConfig(adversarial.ClassTyped, adversarial.CostLight)
	cfg.Limits = []int{8, 64, 1000}
	adversarial.RunModel(t, a, r116crcoreEnv(), cfg).Report(t, a.Name)
}
