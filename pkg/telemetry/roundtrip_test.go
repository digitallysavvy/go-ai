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
		{Key: "pkg/telemetry.SemConvPart", Type: reflect.TypeFor[SemConvPart](), Open: "union / nested-state fields not yet classified, see cr-th-L.md (open list)"},
		{Key: "pkg/telemetry.SemConvSystemInstruction", Type: reflect.TypeFor[SemConvSystemInstruction](), Open: "union / nested-state fields not yet classified, see cr-th-L.md (open list)"},
	})
}
