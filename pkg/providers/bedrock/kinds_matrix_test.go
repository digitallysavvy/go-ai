package bedrock

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// cloneMap copies the top level of the request fields (Depth 1).
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{{
		Row:      "pkg/providers/bedrock.cloneMap",
		Fixtures: kindsmatrix.MapAnyFixtures,
		Depth:    1,
		Copy:     func(src any) any { return cloneMap(src.(map[string]any)) },
	}})
}
