package registry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// cloneMap keeps a map that contains itself as the caller's own value.
	adversarial.Register(adversarial.Entry{
		Name: "registry.cloneMap",
		Call: func(v any) (any, error) { return cloneMap(map[string]any{"v": v}), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "registry.cloneMapPath",
		Call: func(v any) (any, error) { return cloneMapPath(map[string]any{"v": v}, cycleguard.New()), nil },
	})
}

var references = map[string]string{
	"registry.cloneMap":     kindsmatrix.ReferenceCommit,
	"registry.cloneMapPath": "none: the Path variant is new in the round-105 sweep",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// cloneMapPath copies the maps nested at any depth; a slice or any other
// container below is shared (documented: "copies in and the maps nested in
// it"; cr-th-H2.md O2), so the fixtures hold maps and scalars.
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{{
		Row: "pkg/registry.cloneMapPath",
		Fixtures: func() map[string]any {
			return map[string]any{
				"maps-nested": map[string]any{"a": map[string]any{"b": map[string]any{"c": "d", "n": 1.5}}, "s": "x"},
				"maps-wide":   map[string]any{"m1": map[string]any{"k": 1.0}, "m2": map[string]any{}, "z": nil},
			}
		},
		Copy: func(src any) any { return cloneMapPath(src.(map[string]any), cycleguard.New()) },
	}})
}
