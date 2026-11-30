package anthropicaws

import (
	"net/http"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// cloneHTTPClient copies the client struct: its fields are independent, the
// transport and jar it points at are shared on purpose (Depth 1).
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{{
		Row: "pkg/providers/anthropicaws.cloneHTTPClient",
		Fixtures: func() map[string]any {
			return map[string]any{"client": &http.Client{Timeout: time.Second, Transport: http.DefaultTransport}}
		},
		Depth: 1,
		Copy:  func(src any) any { return cloneHTTPClient(src.(*http.Client)) },
	}})
}
