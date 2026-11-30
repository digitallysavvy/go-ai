package schema

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/schema", []jsonrt.Case{
		{Key: "pkg/schema.StructValidator", Type: reflect.TypeFor[StructValidator]()},
		{Key: "pkg/schema.JSONSchemaValidator", Type: reflect.TypeFor[JSONSchemaValidator]()},
		{Key: "pkg/schema.OrderedSchema", Type: reflect.TypeFor[OrderedSchema]()},
		{Key: "pkg/schema.SimpleJSONSchema", Type: reflect.TypeFor[SimpleJSONSchema]()},
		{Key: "pkg/schema.SimpleStructSchema", Type: reflect.TypeFor[SimpleStructSchema]()},
	})
}
