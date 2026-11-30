package workflow

import (
	"reflect"
	"sort"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

type r110coreNilJS struct{}

func (r110coreNilJS) Validate(interface{}) error         { return nil }
func (r110coreNilJS) JSONSchema() map[string]interface{} { return nil }

type r110coreNilJSSchema struct{}

func (r110coreNilJSSchema) Validator() schema.Validator { return r110coreNilJS{} }

func r110coreForms() map[string]interface{} {
	pop := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}
	return map[string]interface{}{
		"nil":               nil,
		"simple-nil":        (*schema.SimpleJSONSchema)(nil),
		"simple-zero":       &schema.SimpleJSONSchema{},
		"simple-nilmap":     schema.NewSimpleJSONSchema(nil),
		"simple-empty":      schema.NewSimpleJSONSchema(map[string]interface{}{}),
		"simple-pop":        schema.NewSimpleJSONSchema(pop),
		"structs-nil":       (*schema.SimpleStructSchema)(nil),
		"structs-zero":      &schema.SimpleStructSchema{},
		"jsv-nil":           (*schema.JSONSchemaValidator)(nil),
		"jsv-zero":          &schema.JSONSchemaValidator{},
		"jsv-nilmap":        schema.NewJSONSchema(nil),
		"jsv-empty":         schema.NewJSONSchema(map[string]interface{}{}),
		"jsv-pop":           schema.NewJSONSchema(pop),
		"sv-nil":            (*schema.StructValidator)(nil),
		"sv-zero":           &schema.StructValidator{},
		"ordered-nil":       (*schema.OrderedSchema)(nil),
		"ordered-zero":      &schema.OrderedSchema{},
		"map-nil":           map[string]interface{}(nil),
		"map-empty":         map[string]interface{}{},
		"map-pop":           pop,
		"custom-nil-js":     r110coreNilJS{},
		"custom-schema-nil": r110coreNilJSSchema{},
	}
}

func r110coreSortedNames(m map[string]interface{}) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

// SerializeToolSet gives a tool whose Parameters / OutputSchema is a no-schema
// form (IsNoneValue) the definition of a tool without a schema.
func TestR110coreSerializeToolNoSchemaForms(t *testing.T) {
	want, err := SerializeToolSet([]types.Tool{{Name: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	forms := r110coreForms()
	for _, name := range r110coreSortedNames(forms) {
		f := forms[name]
		if !schema.IsNoneValue(f) {
			continue
		}
		got, err := SerializeToolSet([]types.Tool{{Name: "t", Parameters: f, OutputSchema: f}})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got["t"], want["t"]) {
			t.Errorf("%s: %+v differs from the no-schema tool's %+v", name, got["t"], want["t"])
		}
	}
}
