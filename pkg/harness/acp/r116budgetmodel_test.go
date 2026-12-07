package acp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The budget model for the ACP settings (round 116): rejectCyclicSettings and
// the CreateACP cloner, with the recipe planted at every position of Settings
// that can hold a container (found by reflection, not listed by hand).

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

// r116budgetmodelNotEncoded are the positions of Settings.BuiltinTools that
// the harness neither encodes nor copies: serializeBuiltinTools reads the name,
// the native name, the title, the use kind and Tool.Parameters only
// (TestR116budgetmodelBuiltinToolsReadOnlyParameters holds that true).
var r116budgetmodelNotEncoded = func() map[string]bool {
	out := map[string]bool{}
	for _, s := range adversarial.Slots(reflect.TypeOf(Settings{})) {
		if strings.HasPrefix(s.Name, "BuiltinTools[x].Tool.") && s.Name != "BuiltinTools[x].Tool.Parameters" {
			out[s.Name] = true
		}
	}
	return out
}()

func r116budgetmodelPositions(call func(slot adversarial.Slot, v any) adversarial.CallOutcome, skip func(name string) map[string]string) []adversarial.Position {
	var out []adversarial.Position
	for _, slot := range adversarial.Slots(reflect.TypeOf(Settings{})) {
		out = append(out, adversarial.Position{Name: slot.Name, SkipProps: skip(slot.Name),
			Call: func(v any) adversarial.CallOutcome { return call(slot, v) }})
	}
	return out
}

func r116budgetmodelReject(slot adversarial.Slot, v any) adversarial.CallOutcome {
	var s Settings
	slot.Plant(reflect.ValueOf(&s).Elem(), v)
	err := rejectCyclicSettings(s)
	return adversarial.CallOutcome{Err: err, Rejected: err != nil && strings.Contains(err.Error(), "is too large")}
}

func TestR116budgetmodelRejectCyclicSettings(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:     "acp.rejectCyclicSettings",
		Covers:   []string{"pkg/harness/acp.rejectCyclicSettings", "pkg/harness/acp.rejectCyclicSettings.encodable", "pkg/harness/acp.rejectCyclicSettings.tooShared"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.DefaultWeights,
		UnitsOff: true,
		Positions: r116budgetmodelPositions(r116budgetmodelReject, func(name string) map[string]string {
			if r116budgetmodelNotEncoded[name] {
				return map[string]string{"P3-reject": "not read by serializeBuiltinTools"}
			}
			return nil
		}),
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostMedium)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}

// The exemption above holds: a value planted in any other field of a builtin
// tool does not reach the catalog the bridge is sent.
func TestR116budgetmodelBuiltinToolsReadOnlyParameters(t *testing.T) {
	marker := map[string]any{"r116marker": "planted"}
	for _, slot := range adversarial.Slots(reflect.TypeOf(Settings{})) {
		if !strings.HasPrefix(slot.Name, "BuiltinTools[x].Tool.") {
			continue
		}
		var s Settings
		slot.Plant(reflect.ValueOf(&s).Elem(), marker)
		b, err := json.Marshal(serializeBuiltinTools(s.BuiltinTools))
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Contains(string(b), "r116marker")
		if want := slot.Name == "BuiltinTools[x].Tool.Parameters"; got != want {
			t.Errorf("%s: reaches the bridge catalog = %v, want %v", slot.Name, got, want)
		}
	}
}

// r116budgetmodelContainers collects the identities of the maps, slices and
// pointers reachable from v through exported fields (what the cloner copies),
// skipping zero-size pointers (they all share one address).
func r116budgetmodelContainers(v reflect.Value, out map[uintptr]bool, seen map[[2]uintptr]bool) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			r116budgetmodelContainers(v.Elem(), out, seen)
		}
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if v.IsNil() || (v.Kind() != reflect.Pointer && v.Len() == 0) || v.Type().Elem().Size() == 0 && v.Kind() != reflect.Map {
			return
		}
		key := [2]uintptr{v.Pointer(), uintptr(v.Kind())}
		if seen[key] {
			return
		}
		seen[key] = true
		out[v.Pointer()] = true
		switch v.Kind() {
		case reflect.Pointer:
			r116budgetmodelContainers(v.Elem(), out, seen)
		case reflect.Map:
			for it := v.MapRange(); it.Next(); {
				r116budgetmodelContainers(it.Value(), out, seen)
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				r116budgetmodelContainers(v.Index(i), out, seen)
			}
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			r116budgetmodelContainers(v.Index(i), out, seen)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				r116budgetmodelContainers(v.Field(i), out, seen)
			}
		}
	}
}

// r116budgetmodelClone runs the CreateACP cloner on Settings holding v at the
// slot. A container of the clone that the caller's value also holds is an
// aliasing error (the harness would send what the caller can still change).
func r116budgetmodelClone(slot adversarial.Slot, v any) adversarial.CallOutcome {
	var s Settings
	slot.Plant(reflect.ValueOf(&s).Elem(), v)
	clone := s
	if err := cloneCallerSettings(&clone); err != nil {
		return adversarial.CallOutcome{Err: err}
	}
	orig, copied := map[uintptr]bool{}, map[uintptr]bool{}
	r116budgetmodelContainers(reflect.ValueOf(s), orig, map[[2]uintptr]bool{})
	r116budgetmodelContainers(reflect.ValueOf(clone), copied, map[[2]uintptr]bool{})
	for p := range copied {
		if orig[p] {
			return adversarial.CallOutcome{Out: clone, Err: fmt.Errorf("a container of the clone is the caller's own (aliasing)")}
		}
	}
	return adversarial.CallOutcome{Out: clone}
}

func TestR116budgetmodelCloneSettings(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:     "acp.cloneCallerSettings",
		Covers:   []string{"pkg/harness/acp.cloneSettingsValue", "pkg/harness/acp.settingsCloner.clone"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.DefaultWeights,
		UnitsOff: true,
		Positions: r116budgetmodelPositions(r116budgetmodelClone, func(string) map[string]string {
			return map[string]string{"P3-reject": "a clone has no error path for size", "P3-accept": "same", "P4-bound": "same"}
		}),
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostMedium)
	cfg.Limits = []int{8}
	cfg.Ladders = false
	cfg.Random = min(cfg.Random, 5000)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}

// resolveLaunchEnvironment (profile data): the budget check before the resolve
// and the launch-environment encoding (round 116 crharness).
func TestR116crharnessBudgetResolveLaunchEnvironment(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:     "acp.resolveLaunchEnvironment",
		Covers:   []string{"pkg/harness/acp.resolveLaunchEnvironment"},
		Class:    adversarial.ClassMarshal,
		Weights:  adversarial.DefaultWeights,
		UnitsOff: true,
		Positions: []adversarial.Position{{Name: "profile.opt", Call: func(v any) adversarial.CallOutcome {
			_, err := resolveLaunchEnvironment(map[string]any{"opt": v}, gatewayValues{})
			return adversarial.CallOutcome{Err: err, Rejected: err != nil && strings.Contains(err.Error(), "is too large")}
		}}},
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostMedium)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}
