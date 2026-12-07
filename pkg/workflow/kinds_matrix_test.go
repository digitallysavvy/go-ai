package workflow

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// cloneChunk copies the top level of a UI chunk (Depth 1). The walker rows of
// ValidateSerializableToolInput are covered by the v0.5.2 oracle matrix
// (TestR110wfvMatrixAgainstV052: every value kind x schema shape with a time
// bound per case), not by an adversarial.Register entry here.
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{{
		Row:      "pkg/workflow.cloneChunk",
		Fixtures: kindsmatrix.MapAnyFixtures,
		Depth:    1,
		Copy:     func(src any) any { return map[string]any(cloneChunk(ai.UIMessageChunk(src.(map[string]any)))) },
	}})
}
