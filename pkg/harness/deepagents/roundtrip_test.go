package deepagents

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/deepagents", []jsonrt.Case{
		{Key: "pkg/harness/deepagents.StartMessage", Type: reflect.TypeFor[StartMessage](), Open: "union / nested-state fields not yet classified, see cr-th-L.md (open list)", OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
	})
}
