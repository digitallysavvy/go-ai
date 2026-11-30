package types

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// copyRaw copies the top level of a usage's raw map (Depth 1; nil for an empty map).
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckClones(t, []kindsmatrix.Clone{{
		Row:      "pkg/provider/types.copyRaw",
		Fixtures: kindsmatrix.MapAnyFixtures,
		Depth:    1,
		Copy:     func(src any) any { return copyRaw(src.(map[string]any)) },
	}})
}
