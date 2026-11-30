package workflow

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// cloneChunk copies the top level of a UI chunk (Depth 1). The file is not
// named kinds_matrix_test.go on purpose: registrylint then requires an entry
// for ValidateSerializableToolInput there, and that entry is built elsewhere.
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{{
		Row:      "pkg/workflow.cloneChunk",
		Fixtures: kindsmatrix.MapAnyFixtures,
		Depth:    1,
		Copy:     func(src any) any { return map[string]any(cloneChunk(ai.UIMessageChunk(src.(map[string]any)))) },
	}})
}
