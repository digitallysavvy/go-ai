package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The clone model (adversarial.RunCloneModel) for the shared-memo clones and
// merges of this package: never reject, linear, sharing shape kept.

func r117budgetCloneAdapters() []adversarial.CloneAdapter {
	toMap := func(v any) map[string]any {
		if m, ok := v.(map[string]any); ok {
			return m
		}
		return map[string]any{"v": v}
	}
	return []adversarial.CloneAdapter{{
		Name:   "ai.cloneUIValue",
		Covers: []string{"pkg/ai.cloneUIValuePath", "pkg/ai.cloneUIMessageChunkPath"},
		Class:  adversarial.ClassJSON,
		Call:   func(v any) (any, error) { return cloneUIValue(v), nil },
	}, {
		Name:   "ai.cloneSchemaMap",
		Covers: []string{"pkg/ai.cloneSchemaMapPath", "pkg/ai.cloneSchemaValue"},
		Class:  adversarial.ClassJSON,
		Call:   func(v any) (any, error) { return cloneSchemaMap(toMap(v)), nil },
	}, {
		Name:   "ai.cloneApprovalJSON",
		Covers: []string{"pkg/ai.cloneApprovalJSONPath"},
		Class:  adversarial.ClassJSON,
		Call:   func(v any) (any, error) { return cloneApprovalJSON(v), nil },
	}, {
		Name:   "ai.mergeUIMaps",
		Covers: []string{"pkg/ai.mergeUIMapsPath"},
		Class:  adversarial.ClassJSON,
		// merged with a one-key map: the value is the base, so its shared containers are
		// the ones that must stay shared
		Call: func(v any) (any, error) {
			return mergeUIMaps(toMap(v), map[string]any{"r117": "x"}), nil
		},
		Equal: nil,
	}}
}

func TestR117budgetCloneModel(t *testing.T) {
	for _, a := range r117budgetCloneAdapters() {
		t.Run(a.Name, func(t *testing.T) {
			cfg := adversarial.StandardCloneConfig(a.Class)
			cfg.SetAfter = cycleguard.SetCopiesAfterForTest
			adversarial.RunCloneModel(t, a, cfg).Report(t, a.Name)
		})
	}
}
