package providerutils

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// One definition of "no schema" (round-109 integrator, Apply 1): the
// response-format helpers and WithoutTypedNilSchemas both answer by
// schema.IsNoneValue. Before, ResponseFormatJSONSchema returned a zero wrapper
// (or a validator holding a nil map) as a non-nil interface, which callers
// sent as "schema": {} or "schema": null (core CR 1).
func TestR109integResponseFormatSchemaUsesIsNoneValue(t *testing.T) {
	none := map[string]interface{}{
		"nil SimpleJSON":       (*schema.SimpleJSONSchema)(nil),
		"zero SimpleJSON":      &schema.SimpleJSONSchema{},
		"SimpleJSON(nil map)":  schema.NewSimpleJSONSchema(nil),
		"nil SimpleStruct":     (*schema.SimpleStructSchema)(nil),
		"zero SimpleStruct":    &schema.SimpleStructSchema{},
		"nil JSONSchema":       (*schema.JSONSchemaValidator)(nil),
		"zero JSONSchema":      &schema.JSONSchemaValidator{},
		"NewJSONSchema(nil)":   schema.NewJSONSchema(nil),
		"nil StructValidator":  (*schema.StructValidator)(nil),
		"zero StructValidator": &schema.StructValidator{},
		"nil Ordered":          (*schema.OrderedSchema)(nil),
		"nil map":              map[string]interface{}(nil),
	}
	for name, v := range none {
		if !schema.IsNoneValue(v) {
			t.Errorf("%s: IsNoneValue = false", name)
		}
		if got := ResponseFormatJSONSchema(v); got != nil {
			t.Errorf("%s: ResponseFormatJSONSchema = %#v, want untyped nil", name, got)
		}
		if got := ResponseFormatJSONSchemaOrdered(v); got != nil {
			t.Errorf("%s: ResponseFormatJSONSchemaOrdered = %#v, want untyped nil", name, got)
		}
		rf, _ := ChatResponseFormat(&provider.ResponseFormat{Type: "json", Schema: v}, ChatResponseFormatOptions{StructuredOutputs: true})
		if !reflect.DeepEqual(rf, map[string]interface{}{"type": "json_object"}) {
			t.Errorf("%s: ChatResponseFormat = %v, want json_object", name, rf)
		}
		in := &provider.GenerateOptions{
			ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: v},
			Tools:          []types.Tool{{Name: "t", Parameters: v}},
		}
		out := WithoutTypedNilSchemas(in)
		if out.ResponseFormat.Schema != nil || out.Tools[0].Parameters != nil {
			t.Errorf("%s: WithoutTypedNilSchemas kept the value", name)
		}
		if in.ResponseFormat.Schema == nil && v != nil {
			t.Errorf("%s: caller's options modified", name)
		}
	}

	// Present schemas, including the two empty schemas {}: never dropped.
	present := map[string]struct {
		v    interface{}
		want string
	}{
		"empty map":    {map[string]interface{}{}, `{}`},
		"zero Ordered": {&schema.OrderedSchema{}, `{}`},
		"SimpleJSON":   {schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object"}), `{"type":"object"}`},
		"JSONSchema":   {schema.NewJSONSchema(map[string]interface{}{"type": "string"}), `{"type":"string"}`},
	}
	for name, tc := range present {
		if schema.IsNoneValue(tc.v) {
			t.Errorf("%s: IsNoneValue = true", name)
		}
		for fn, f := range map[string]func(interface{}) interface{}{"plain": ResponseFormatJSONSchema, "ordered": ResponseFormatJSONSchemaOrdered} {
			got := f(tc.v)
			b, err := json.Marshal(got)
			if got == nil || err != nil || string(b) != tc.want {
				t.Errorf("%s %s: got %s (%v), want %s", name, fn, b, err, tc.want)
			}
		}
		in := &provider.GenerateOptions{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: tc.v}}
		if WithoutTypedNilSchemas(in) != in {
			t.Errorf("%s: WithoutTypedNilSchemas copied options holding a present schema", name)
		}
	}
	// A struct schema is present and keeps its generated schema.
	type pt struct {
		A string `json:"a"`
	}
	ss := schema.NewSimpleStructSchema(reflect.TypeOf(pt{}))
	if schema.IsNoneValue(ss) || ResponseFormatJSONSchema(ss) == nil {
		t.Errorf("struct schema dropped")
	}
}
