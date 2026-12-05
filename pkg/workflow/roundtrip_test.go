package workflow

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/workflow", []jsonrt.Case{
		{Key: "pkg/workflow.SerializableToolDef", Type: reflect.TypeFor[SerializableToolDef](), Normalised: map[string]string{"(unexported state)": "state derived by the decoder"}},
	})
}
