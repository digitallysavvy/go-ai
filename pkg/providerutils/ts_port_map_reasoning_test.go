package providerutils

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports packages/provider-utils/src/map-reasoning-to-provider.test.ts.

func tsReasoningPtr(l types.ReasoningLevel) *types.ReasoningLevel { return &l }

func TestTSPortMapReasoningToProviderEffort(t *testing.T) {
	type M = map[types.ReasoningLevel]string
	effortMap := M{"minimal": "low", "low": "low", "medium": "medium", "high": "high", "xhigh": "max", "max": "max"}
	compat := func(level, effort string) []types.Warning {
		return []types.Warning{{Type: "compatibility", Feature: "reasoning",
			Details: `reasoning "` + level + `" is not directly supported by this model. mapped to effort "` + effort + `".`}}
	}
	strp := func(s string) *string { return &s }

	cases := []struct {
		name         string
		reasoning    *types.ReasoningLevel
		effortMap    M
		providerOpts *string
		want         string
		wantOK       bool
		wantWarnings []types.Warning
	}{
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > returns mapped value with no warning for direct match
		{"direct match, no warning", tsReasoningPtr("medium"), effortMap, nil, "medium", true, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > returns mapped value with compatibility warning for renamed match
		{"renamed match, compatibility warning", tsReasoningPtr("minimal"), effortMap, nil, "low", true, compat("minimal", "low")},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > returns mapped value with compatibility warning for "xhigh"
		{"xhigh, compatibility warning", tsReasoningPtr("xhigh"), effortMap, nil, "max", true, compat("xhigh", "max")},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > maps an unsupported level to the next lower supported level
		{"unsupported level maps to next lower", tsReasoningPtr("xhigh"), M{"low": "low", "medium": "medium", "high": "high", "max": "max"}, nil, "high", true, compat("xhigh", "high")},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > maps to the next higher supported level when no lower level is supported
		{"next higher when no lower level", tsReasoningPtr("minimal"), M{"low": "low", "high": "high"}, nil, "low", true, compat("minimal", "low")},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > does not round a reasoning level down to "none"
		{"does not round down to none", tsReasoningPtr("minimal"), M{"none": "none", "low": "low", "high": "high"}, nil, "low", true, compat("minimal", "low")},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > maps "none" directly when supported
		{"none directly when supported", tsReasoningPtr("none"), M{"none": "none", "low": "low"}, nil, "none", true, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > maps an unsupported "none" to the lowest supported level
		{"unsupported none maps to lowest supported", tsReasoningPtr("none"), M{"low": "low", "medium": "medium", "high": "high"}, nil, "low", true, compat("none", "low")},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > returns undefined with unsupported warning for an empty effortMap
		{"empty effortMap, unsupported warning", tsReasoningPtr("high"), M{}, nil, "", false,
			[]types.Warning{{Type: "unsupported", Feature: "reasoning", Details: `reasoning "high" is not supported by this model.`}}},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > returns the provider options effort unchanged
		{"provider options effort unchanged", tsReasoningPtr("xhigh"), M{"low": "low", "high": "high"}, strp("turbo"), "turbo", true, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > maps the reasoning value when the provider options effort is null
		{"provider options effort null maps reasoning (nil pointer)", tsReasoningPtr("high"), effortMap, nil, "high", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var warnings []types.Warning
			got, ok := MapReasoningToProviderEffort(tc.reasoning, tc.effortMap, tc.providerOpts, &warnings)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("got %q, %v; want %q, %v", got, ok, tc.want, tc.wantOK)
			}
			if len(warnings) != len(tc.wantWarnings) || (len(warnings) > 0 && !reflect.DeepEqual(warnings, tc.wantWarnings)) {
				t.Fatalf("warnings = %#v; want %#v", warnings, tc.wantWarnings)
			}
		})
	}

	// One TS it.each case with two parameters (undefined, "provider-default"):
	// one unit, one subtest per parameter.
	// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderEffort > returns undefined with no warning for %s reasoning
	t.Run("undefined or provider-default reasoning, no warning", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			reasoning *types.ReasoningLevel
		}{
			{"undefined", nil},
			{"provider-default", tsReasoningPtr("provider-default")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var warnings []types.Warning
				got, ok := MapReasoningToProviderEffort(tc.reasoning, effortMap, nil, &warnings)
				if got != "" || ok {
					t.Fatalf("got %q, %v; want %q, %v", got, ok, "", false)
				}
				if len(warnings) != 0 {
					t.Fatalf("warnings = %#v; want none", warnings)
				}
			})
		}
	})
}

func TestTSPortIsCustomReasoning(t *testing.T) {
	// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: isCustomReasoning > returns false for undefined
	t.Run("false for undefined", func(t *testing.T) {
		if IsCustomReasoning(nil) {
			t.Fatal("nil must not be custom")
		}
	})
	// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: isCustomReasoning > returns false for provider-default
	t.Run("false for provider-default", func(t *testing.T) {
		if IsCustomReasoning(tsReasoningPtr("provider-default")) {
			t.Fatal("provider-default must not be custom")
		}
	})
	// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: isCustomReasoning > returns true for none
	t.Run("true for none", func(t *testing.T) {
		if !IsCustomReasoning(tsReasoningPtr("none")) {
			t.Fatal("none must be custom")
		}
	})
	// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: isCustomReasoning > returns true for all reasoning levels
	t.Run("true for all reasoning levels", func(t *testing.T) {
		for _, v := range []types.ReasoningLevel{"minimal", "low", "medium", "high", "xhigh", "max"} {
			if !IsCustomReasoning(tsReasoningPtr(v)) {
				t.Fatalf("%s must be custom", v)
			}
		}
	})
}

func TestTSPortMapReasoningToProviderBudget(t *testing.T) {
	intp := func(i int) *int { return &i }
	cases := []struct {
		name         string
		reasoning    types.ReasoningLevel
		opts         ReasoningBudgetOptions
		want         int
		wantWarnings []types.Warning
	}{
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderBudget > returns correct budget for known key
		{"known key", "medium", ReasoningBudgetOptions{MaxOutputTokens: 64000, MaxReasoningBudget: 64000}, 19200, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderBudget > caps result at maxReasoningBudget
		{"caps at maxReasoningBudget", "xhigh", ReasoningBudgetOptions{MaxOutputTokens: 64000, MaxReasoningBudget: 50000}, 50000, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderBudget > maps max to 95 percent of max output tokens
		{"max is 95 percent", "max", ReasoningBudgetOptions{MaxOutputTokens: 64000, MaxReasoningBudget: 64000}, 60800, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderBudget > floors result at default minReasoningBudget of 1024
		{"floors at default min 1024", "minimal", ReasoningBudgetOptions{MaxOutputTokens: 10000, MaxReasoningBudget: 10000}, 1024, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderBudget > respects custom minReasoningBudget
		{"custom minReasoningBudget", "minimal", ReasoningBudgetOptions{MaxOutputTokens: 10000, MaxReasoningBudget: 10000, MinReasoningBudget: intp(512)}, 512, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderBudget > respects custom budgetPercentages
		{"custom budgetPercentages", "medium", ReasoningBudgetOptions{MaxOutputTokens: 10000, MaxReasoningBudget: 10000, BudgetPercentages: map[types.ReasoningLevel]float64{"medium": 0.5}}, 5000, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderBudget > uses the default percentage for a level missing from custom budgetPercentages
		{"default percentage for a level missing from custom", "high", ReasoningBudgetOptions{MaxOutputTokens: 64000, MaxReasoningBudget: 64000, BudgetPercentages: map[types.ReasoningLevel]float64{"medium": 0.5}}, 38400, nil},
		// TS: packages/provider-utils/src/map-reasoning-to-provider.test.ts :: mapReasoningToProviderBudget > maps "none" to the minimum reasoning budget
		{"none maps to the minimum budget", "none", ReasoningBudgetOptions{MaxOutputTokens: 64000, MaxReasoningBudget: 64000, MinReasoningBudget: intp(128)}, 128,
			[]types.Warning{{Type: "compatibility", Feature: "reasoning", Details: `reasoning "none" is not supported by this model. mapped to the minimum reasoning budget of 128 tokens.`}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var warnings []types.Warning
			if got := MapReasoningToProviderBudget(tc.reasoning, tc.opts, &warnings); got != tc.want {
				t.Fatalf("got %d; want %d", got, tc.want)
			}
			if len(warnings) != len(tc.wantWarnings) || (len(warnings) > 0 && !reflect.DeepEqual(warnings, tc.wantWarnings)) {
				t.Fatalf("warnings = %#v; want %#v", warnings, tc.wantWarnings)
			}
		})
	}
}
