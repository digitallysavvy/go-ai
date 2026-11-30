package tool

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/openai/tool", []jsonrt.Case{
		{Key: "pkg/providers/openai/tool.CodeInterpreterNetworkPolicy", Type: reflect.TypeFor[CodeInterpreterNetworkPolicy]()},
	})
}
