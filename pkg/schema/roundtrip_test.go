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
		// The four wrappers below are marshal-only (no UnmarshalJSON; their
		// state is unexported), so a filled zero value marshals as {} and the
		// round trip proved nothing (round 112 core note). They are built
		// with real schemas and their marshaled form is pinned instead.
		{Key: "pkg/schema.JSONSchemaValidator", Type: reflect.TypeFor[JSONSchemaValidator](), OneWay: oneWay,
			Make: func() any { return NewJSONSchema(roundtripSchema()) }},
		{Key: "pkg/schema.OrderedSchema", Type: reflect.TypeFor[OrderedSchema](), OneWay: oneWay,
			Make: func() any {
				s, err := NewOrderedSchema([]byte(`{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"integer","minimum":1}},"required":["z"]}`))
				if err != nil {
					panic(err)
				}
				return s
			}},
		{Key: "pkg/schema.SimpleJSONSchema", Type: reflect.TypeFor[SimpleJSONSchema](), OneWay: oneWay,
			Make: func() any { return NewSimpleJSONSchema(roundtripSchema()) }},
		{Key: "pkg/schema.SimpleStructSchema", Type: reflect.TypeFor[SimpleStructSchema](), OneWay: oneWay,
			Make: func() any { return NewSimpleStructSchema(reflect.TypeFor[roundtripStruct]()) }},
	})
}

const oneWay = "marshal-only wrapper (no UnmarshalJSON, unexported state): the golden pins the schema it marshals to"

func roundtripSchema() map[string]interface{} {
	return map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"name": map[string]interface{}{"type": "string"}, "n": map[string]interface{}{"type": "number"}},
		"required":   []interface{}{"name"},
	}
}

type roundtripStruct struct {
	Name string  `json:"name"`
	N    float64 `json:"n,omitempty"`
}
