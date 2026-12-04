package registry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The clone model (adversarial.RunCloneModel) for the shared-memo clones and
// merges of this package: never reject, linear, sharing shape kept.

func r117budgetToMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"v": v}
}

func TestR117budgetCloneModel(t *testing.T) {
	for _, a := range []adversarial.CloneAdapter{
		{
			Name:   "registry.cloneMap",
			Covers: []string{"pkg/registry.cloneMapPath"},
			Class:  adversarial.ClassJSON,
			// copies the maps and passes every other value (a slice) through: the output may hold the input's slices
			MayAlias: true,
			Call:     func(v any) (any, error) { return cloneMap(r117budgetToMap(v)), nil },
		},
	} {
		t.Run(a.Name, func(t *testing.T) {
			cfg := adversarial.StandardCloneConfig(a.Class)
			cfg.SetAfter = cycleguard.SetCopiesAfterForTest
			adversarial.RunCloneModel(t, a, cfg).Report(t, a.Name)
		})
	}
}
