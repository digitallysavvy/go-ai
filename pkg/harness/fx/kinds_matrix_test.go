package fx

import (
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{
		{
			Row: "pkg/harness/fx.cloneHeader",
			Fixtures: func() map[string]any {
				return map[string]any{
					"header": http.Header{"Content-Type": {"application/json"}, "X-Multi": {"a", "b"}},
					"empty":  http.Header{},
				}
			},
			Copy: func(src any) any { return cloneHeader(src.(http.Header)) },
		},
		{
			// copyObject copies the object's own keys; its values are shared on purpose (Depth 1)
			Row: "pkg/harness/fx.copyObject",
			Fixtures: func() map[string]any {
				o := jsonorder.New()
				o.Set("b", "x")
				o.Set("a", 1.5)
				o.Set("n", nil)
				return map[string]any{"object": o}
			},
			Depth: 1,
			Show:  func(v any) string { return v.(*jsonorder.Object).String() },
			Mutate: func(v any) {
				o := v.(*jsonorder.Object)
				o.Set("zz", "mutated")
				o.Delete("b")
				o.Set("a", "changed")
			},
			Copy: func(src any) any { return copyObject(src.(*jsonorder.Object)) },
		},
	})
}
