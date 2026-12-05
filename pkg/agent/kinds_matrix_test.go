package agent

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// cloneAgentStringAnyMap copies the top level of the map; the values are
// shared on purpose (Depth 1).
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{{
		Row:      "pkg/agent.cloneAgentStringAnyMap",
		Fixtures: kindsmatrix.MapAnyFixtures,
		Depth:    1,
		Copy:     func(src any) any { return cloneAgentStringAnyMap(src.(map[string]any)) },
	}})
}
