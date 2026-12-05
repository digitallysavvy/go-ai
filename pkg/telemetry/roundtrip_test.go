package telemetry

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/telemetry", []jsonrt.Case{
		{Key: "pkg/telemetry.SemConvPart", Type: reflect.TypeFor[SemConvPart](), Normalised: map[string]string{"(value)": "map type: a nil map is written as {} and reads back as an empty map, and numbers read back as float64"}},
		{Key: "pkg/telemetry.SemConvSystemInstruction", Type: reflect.TypeFor[SemConvSystemInstruction](), Normalised: map[string]string{"(value)": "map type: a nil map is written as {} and reads back as an empty map, and numbers read back as float64"}},
	})
}
