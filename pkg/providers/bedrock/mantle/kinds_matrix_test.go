package mantle

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckClones(t, []kindsmatrix.Clone{{
		Row: "pkg/providers/bedrock/mantle.copyHeaders",
		Fixtures: func() map[string]any {
			return map[string]any{
				"headers": map[string]string{"Authorization": "x", "X-A": "b"},
				"empty":   map[string]string{},
			}
		},
		Copy: func(src any) any { return copyHeaders(src.(map[string]string)) },
	}})
}
