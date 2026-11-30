package ai

import (
	"context"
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

// Every place of the package that decides "is there a schema" for a tool's
// Parameters / OutputSchema gives, for each form IsNoneValue calls no schema,
// the answer it gives for nil (no panic), and for each other form a present
// schema (the nil answer differs).
func TestR110coreToolSchemaDeciders(t *testing.T) {
	forms := r110coreForms()
	nilTool := types.Tool{Name: "t"}
	wantFP, err := FingerprintTools([]types.Tool{nilTool})
	if err != nil {
		t.Fatal(err)
	}
	wantRT, err := GetRealtimeToolDefinitions([]types.Tool{nilTool})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range r110coreSortedNames(forms) {
		f := forms[name]
		none := schema.IsNoneValue(f)
		t.Run(name, func(t *testing.T) {
			tool := types.Tool{Name: "t", Parameters: f}
			fp, err := FingerprintTools([]types.Tool{tool})
			if err != nil {
				t.Fatalf("FingerprintTools: %v", err)
			}
			rt, err := GetRealtimeToolDefinitions([]types.Tool{tool})
			if err != nil {
				t.Fatalf("GetRealtimeToolDefinitions: %v", err)
			}
			validatorNil := toolCallInputValidator(&tool) == nil
			emptyJSON := reflect.DeepEqual(toolInputJSONSchema(&tool), emptyToolInputJSONSchema())
			uiValidatorNil := schemaValidatorFor(f) == nil
			if none {
				if !reflect.DeepEqual(fp, wantFP) {
					t.Errorf("fingerprint %v differs from the no-schema tool's %v", fp, wantFP)
				}
				if !reflect.DeepEqual(rt[0].Parameters, wantRT[0].Parameters) {
					t.Errorf("realtime parameters %v differ from the no-schema tool's %v", rt[0].Parameters, wantRT[0].Parameters)
				}
				if !validatorNil || !emptyJSON || !uiValidatorNil {
					t.Errorf("no-schema form: validator nil %v, input schema is the empty object schema %v, ui validator nil %v", validatorNil, emptyJSON, uiValidatorNil)
				}
				return
			}
			if reflect.DeepEqual(fp, wantFP) {
				t.Errorf("a present schema fingerprints like no schema")
			}
			if _, isMap := f.(map[string]interface{}); !isMap && emptyJSON {
				t.Errorf("a present schema reports the empty object schema")
			}
		})
	}
}

// NewTool with a no-schema WithToolSchema is an error, not a tool that
// validates against nothing.
func TestR110coreNewToolNoSchemaIsAnError(t *testing.T) {
	forms := r110coreForms()
	for _, name := range r110coreSortedNames(forms) {
		sc, ok := forms[name].(schema.Schema)
		if !ok || !schema.IsNone(sc) {
			continue
		}
		_, err := NewTool("t", "d", func(ctx context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (string, error) {
			return "", nil
		}, WithToolSchema(sc))
		if err == nil {
			t.Errorf("%s: NewTool accepted a no-schema value", name)
		}
	}
}
