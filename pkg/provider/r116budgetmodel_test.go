package provider

import (
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The budget model for SerializableConfigChecked (round 116).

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

func r116budgetmodelConfigCall(v any) adversarial.CallOutcome {
	out, err := SerializableConfigChecked(map[string]any{"x": v})
	return adversarial.CallOutcome{Out: out, Err: err, Rejected: errors.Is(err, ErrConfigTooShared)}
}

func TestR116budgetmodelSerializableConfig(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:   "provider.SerializableConfigChecked",
		Covers: []string{"pkg/provider.SerializableConfigChecked", "pkg/provider.configSanitizer.sanitizeBudget", "pkg/provider.configSanitizer.derefTrackedConfigValue", "pkg/provider.configSanitizer.sanitize", "pkg/provider.configSanitizer.sanitizeKind", "pkg/provider.configSanitizer.collectStructFields"},
		Class:  adversarial.ClassTyped,
		// a unit of text is 16 bytes here (configByteShift)
		Weights: adversarial.Weights{TextShift: configByteShift, EmbedLast: true, NilFree: true, PtrFused: true},
		// a value nested past maxConfigDepth is dropped whole (nil, nil): bounded too
		RejectAlso: func(o adversarial.CallOutcome) bool { return o.Out == nil || len(o.Out.(map[string]any)) == 0 },
		Extra:      func(*adversarial.Recipe) int { return 1 }, // the map {"x": value} around the recipe
		Positions:  []adversarial.Position{{Name: "config.x", Call: r116budgetmodelConfigCall}},
		// the credential scan of a string costs a regex pass: no 4 KiB strings here (the
		// canonical writers' models carry the text weights)
		MaxStr: 65,
		Kinds: []adversarial.RK{adversarial.RkMap, adversarial.RkSlice, adversarial.RkPtr, adversarial.RkTSlice, adversarial.RkTMap,
			adversarial.RkEmbed, adversarial.RkBox, adversarial.RkArr, adversarial.RkBacking, adversarial.RkWindow,
			adversarial.RkStr, adversarial.RkFloat, adversarial.RkBool, adversarial.RkNull, adversarial.RkNilMap, adversarial.RkEmptyMap,
			adversarial.RkNilSlice, adversarial.RkEmptySlice, adversarial.RkEmptyTMap,
			// boxed values (round 116): a box with a pointer to an interface, an array of maps, a
			// non-empty interface, a one-word box, and the boxes that must have no identity
			adversarial.RkEmbedPtr, adversarial.RkBoxMaps, adversarial.RkBoxSmall, adversarial.RkBoxPtrs, adversarial.RkBoxNE,
			adversarial.RkBoxNil, adversarial.RkBoxFree},
		Skip: adversarial.NoLongStrings,
	}
	cfg := adversarial.StandardConfig(adversarial.ClassTyped, adversarial.CostHeavy)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}

// The check at the entry of a value comes before the work after it is counted:
// the last map keys (their nil values are skipped, no check follows) used to be
// able to pass the budget unnoticed, and the verdict then depended on Go's map
// order.
func TestR116budgetmodelLastKeysCounted(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(8)()
	newMap := func() map[string]any {
		m := map[string]any{}
		for _, c := range "abc" {
			m[strings.Repeat(string(c), 64)] = nil // 4 units of key text each, the nil is skipped
		}
		return m
	}
	shared := newMap()
	for i := 0; i < 50; i++ {
		if _, err := SerializableConfigChecked(map[string]any{"x": []any{shared, shared}}); !errors.Is(err, ErrConfigTooShared) {
			t.Fatalf("run %d: shared map met twice with 13 units inside, limit 8: %v", i, err)
		}
		if _, err := SerializableConfigChecked(map[string]any{"x": []any{newMap(), newMap()}}); err != nil {
			t.Fatalf("run %d: two distinct maps: %v", i, err)
		}
	}
}
