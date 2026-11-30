package anthropic

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/anthropic", []jsonrt.Case{
		{Key: "pkg/providers/anthropic.anthropicStopDetails", Type: reflect.TypeFor[anthropicStopDetails]()},
	})
}
