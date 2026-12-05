package policy

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func init() {
	// toolCloner copies a tool input: a value that contains itself is copied
	// once and keeps its shape (memo), so every kind terminates.
	for _, name := range []string{"policy.toolCloner.value", "policy.toolCloner.reflected"} {
		adversarial.Register(adversarial.Entry{
			Name: name,
			Call: func(v any) (any, error) { return cloneToolInput(map[string]any{"v": v}), nil },
		})
	}
}

var references = map[string]string{
	"policy.toolCloner.value":     kindsmatrix.ReferenceCommit,
	"policy.toolCloner.reflected": kindsmatrix.ReferenceCommit,
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// L03: a tool input copy shares no map, slice or pointer with the original
// (cloneToolInput copies maps, slices, arrays, pointers and exported fields at any depth).
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{{
		Row:      "pkg/policy.cloneToolInput",
		Fixtures: kindsmatrix.MapAnyFixtures,
		Copy:     func(src any) any { return cloneToolInput(src.(map[string]any)) },
	}})
}
