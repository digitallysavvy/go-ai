package codemode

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

// A tool whose Parameters / OutputSchema is a no-schema form (IsNoneValue) has
// no validator and no prompt schema, as a tool without one; none panics.
func TestR110coreToolSchemaDeciders(t *testing.T) {
	forms := r110coreForms()
	for _, name := range r110coreSortedNames(forms) {
		f := forms[name]
		none := schema.IsNoneValue(f)
		t.Run(name, func(t *testing.T) {
			tool := types.Tool{Name: "t", Parameters: f, OutputSchema: f}
			validatorNil := toolInputValidator(tool) == nil
			in, inOK := resolveInputSchema(tool)
			out, outOK := resolveOutputSchema(tool)
			if none {
				if !validatorNil || inOK || outOK || len(in) != 0 || len(out) != 0 {
					t.Errorf("no-schema form: validator nil %v, input schema %v %v, output schema %v %v", validatorNil, in, inOK, out, outOK)
				}
				return
			}
			if m, isMap := f.(map[string]interface{}); isMap && len(m) == 0 {
				return // the empty schema {}: validates nothing, prompts nothing
			}
			if _, empty := f.(*schema.JSONSchemaValidator); empty && reflect.DeepEqual(f, schema.NewJSONSchema(map[string]interface{}{})) {
				return
			}
			if validatorNil && !inOK {
				t.Errorf("a present schema is treated as none: validator nil %v, prompt schema %v", validatorNil, inOK)
			}
		})
	}
}
