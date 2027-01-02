package ai

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The budget model for the canonical writers (round 116): the approval
// signature writer (canonicalJSON) and the tool fingerprint writer
// (hashFingerprintCanonical) over recipes, at small injected limits.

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

func r116budgetmodelCanonical(v any) adversarial.CallOutcome {
	out, err := canonicalJSON(v)
	return adversarial.CallOutcome{Out: out, Err: err, Rejected: errors.Is(err, errCanonicalJSONTooLarge)}
}

func r116budgetmodelFingerprint(v any) adversarial.CallOutcome {
	out, err := hashFingerprintCanonical(v)
	return adversarial.CallOutcome{Out: out, Err: err, Rejected: errors.Is(err, errCanonicalJSONTooLarge)}
}

func r116budgetmodelAdapters() []adversarial.BudgetAdapter {
	w := adversarial.DefaultWeights
	return []adversarial.BudgetAdapter{{
		Name:      "ai.canonicalJSON",
		Covers:    []string{"pkg/ai.canonicalJSON", "pkg/ai.writeCanonicalJSON", "pkg/ai.newCanonicalBudget", "pkg/ai.canonicalTypedTooLarge", "pkg/ai.reuseCanonical", "pkg/ai.rememberCanonical"},
		Class:     adversarial.ClassMarshal,
		Weights:   w,
		Ordered:   false,
		Positions: []adversarial.Position{{Name: "value", Call: r116budgetmodelCanonical}},
		Equal:     func(a, b adversarial.CallOutcome) bool { return bytes.Equal(a.Out.([]byte), b.Out.([]byte)) },
	}, {
		Name:      "ai.hashFingerprintCanonical",
		Covers:    []string{"pkg/ai.hashFingerprintCanonical", "pkg/ai.writeFingerprintCanonical"},
		Class:     adversarial.ClassMarshal,
		Weights:   w,
		Positions: []adversarial.Position{{Name: "value", Call: r116budgetmodelFingerprint}},
		Equal:     func(a, b adversarial.CallOutcome) bool { return a.Out.(string) == b.Out.(string) },
	}}
}

func TestR116budgetmodelCanonicalWriters(t *testing.T) {
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostHeavy)
	for _, a := range r116budgetmodelAdapters() {
		adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
	}
}

// FingerprintTools, the public entry of the fingerprint writer, with the recipe
// planted at every position of types.Tool that can hold a container (found by
// reflection). The fingerprint reads the description, the title and
// Parameters; Parameters has to be a map, so the recipe goes under a key of one.
func r116budgetmodelToolPositions() []adversarial.Position {
	var out []adversarial.Position
	for _, slot := range adversarial.Slots(reflect.TypeOf(types.Tool{})) {
		pos := adversarial.Position{Name: "Tool." + slot.Name}
		if slot.Name != "Parameters" {
			pos.SkipProps = map[string]string{"P3-reject": "FingerprintTools reads Description, Title and Parameters only"}
		}
		pos.Call = func(v any) adversarial.CallOutcome {
			if slot.Name == "Parameters" {
				v = map[string]any{"x": v}
			}
			var tool types.Tool
			slot.Plant(reflect.ValueOf(&tool).Elem(), v)
			out, err := FingerprintTools([]types.Tool{tool})
			return adversarial.CallOutcome{Out: out, Err: err, Rejected: errors.Is(err, errCanonicalJSONTooLarge)}
		}
		out = append(out, pos)
	}
	return out
}

func TestR116budgetmodelFingerprintTools(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:      "ai.FingerprintTools",
		Covers:    []string{"pkg/ai.FingerprintTools"},
		Class:     adversarial.ClassMarshal,
		Weights:   adversarial.DefaultWeights,
		UnitsOff:  true,
		Positions: r116budgetmodelToolPositions(),
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostHeavy)
	cfg.Random = min(cfg.Random, 4000)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}

// The exemption above holds: a value planted in a field of types.Tool other than
// Parameters does not change the fingerprint.
func TestR116budgetmodelFingerprintReadsParametersOnly(t *testing.T) {
	base, err := FingerprintTools([]types.Tool{{Name: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range adversarial.Slots(reflect.TypeOf(types.Tool{})) {
		tool := types.Tool{Name: "t"}
		v := any(map[string]any{"r116marker": "planted"})
		slot.Plant(reflect.ValueOf(&tool).Elem(), v)
		got, err := FingerprintTools([]types.Tool{tool})
		if err != nil {
			t.Fatalf("%s: %v", slot.Name, err)
		}
		if changed, want := got["t"] != base["t"], slot.Name == "Parameters"; changed != want {
			t.Errorf("%s: the fingerprint changed = %v, want %v", slot.Name, changed, want)
		}
	}
}

// The check at the entry of a value comes before its text is counted: the last
// string written used to be able to pass the budget unnoticed.
func TestR116budgetmodelLastStringCounted(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(100)()
	shared := map[string]any{"s": string(make([]byte, 64*200))} // 200 units of text
	value := map[string]any{"a": shared, "b": shared}
	if _, err := canonicalJSON(value); !errors.Is(err, errCanonicalJSONTooLarge) {
		t.Errorf("canonicalJSON: %v, want the budget error", err)
	}
	if _, err := hashFingerprintCanonical(value); !errors.Is(err, errCanonicalJSONTooLarge) {
		t.Errorf("hashFingerprintCanonical: %v, want the budget error", err)
	}
	other := map[string]any{"s": string(make([]byte, 64*200))}
	if _, err := canonicalJSON(map[string]any{"a": shared, "b": other}); err != nil {
		t.Errorf("two distinct containers of the same size were rejected: %v", err)
	}
}
