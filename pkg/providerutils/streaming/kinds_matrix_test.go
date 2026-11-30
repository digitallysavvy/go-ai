package streaming

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func TestCloneNoAliasing(t *testing.T) {
	n := 3
	kindsmatrix.CheckClones(t, []kindsmatrix.Clone{{
		Row:      "pkg/providerutils/streaming.cloneIntPtr",
		Fixtures: func() map[string]any { v := n; return map[string]any{"ptr": &v} },
		Copy:     func(src any) any { return cloneIntPtr(src.(*int)) },
	}})
}
