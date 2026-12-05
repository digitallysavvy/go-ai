package harness

import (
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

// A tool spec / response format schema that is a no-schema form (IsNoneValue)
// is no schema (nil), not the empty schema {} and not a struct's default.
func TestR110coreSchemaDecidersNoSchemaForms(t *testing.T) {
	forms := r110coreForms()
	for _, name := range r110coreSortedNames(forms) {
		f := forms[name]
		none := schema.IsNoneValue(f)
		spec := toolSpecInputSchema(types.Tool{Name: "t", Parameters: f})
		rf := responseFormatSchemaMap(f)
		if none && (spec != nil || rf != nil) {
			t.Errorf("%s: no-schema form gives tool spec schema %v, response format schema %v", name, spec, rf)
		}
		if !none && spec == nil && rf == nil {
			if _, custom := f.(r110coreNilJS); !custom {
				if _, custom := f.(r110coreNilJSSchema); !custom {
					t.Errorf("%s: a present schema is dropped", name)
				}
			}
		}
	}
}
