package openai

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestOpenAISchemaNestedConstraints(t *testing.T) {
	// Draft 7 supports tuple items and both schema and property-list dependencies.
	const input = `{"type":"object","dependencies":{"card":["address"],"primary":{"propertyNames":{"type":"string"}}},"properties":{"entries":{"type":"array","items":[false,{"type":"string","pattern":"a(?=b)"}],"additionalItems":{"type":"string","pattern":"^x"},"contains":{"type":"string","pattern":"a(?=b)"}}}}`
	const want = `{"type":"object","dependencies":{"card":["address"],"primary":{}},"properties":{"entries":{"type":"array","items":[false,{"type":"string"}],"additionalItems":{"type":"string","pattern":"^x"},"contains":{"type":"string"}}}}`
	raw := json.RawMessage(input)
	normalized, warnings, err := NormalizeOpenAISchemaValue(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(normalized)
	if err != nil || string(encoded) != want {
		t.Fatalf("normalized schema = %s, error = %v, want %s", encoded, err, want)
	}
	if string(raw) != input {
		t.Fatalf("input changed to %s", raw)
	}
	wantFeatures := []string{"JSON Schema propertyNames", "JSON Schema pattern with regex lookaround"}
	if len(warnings) != len(wantFeatures) {
		t.Fatalf("warnings = %+v", warnings)
	}
	for i, feature := range wantFeatures {
		if warnings[i].Type != "compatibility" || warnings[i].Feature != feature {
			t.Errorf("warning %d = %+v, want compatibility warning for %s", i, warnings[i], feature)
		}
	}
}

func TestOpenAISchemaNestedRejections(t *testing.T) {
	invalid := map[string]interface{}{"propertyNames": map[string]interface{}{"type": "integer"}}
	for _, test := range []struct {
		name   string
		schema map[string]interface{}
	}{
		{"properties", map[string]interface{}{"properties": map[string]interface{}{"field": invalid}}},
		{"patternProperties", map[string]interface{}{"patternProperties": map[string]interface{}{"^field": invalid}}},
		{"additionalProperties", map[string]interface{}{"additionalProperties": invalid}},
		{"additionalItems", map[string]interface{}{"additionalItems": invalid}},
		{"tuple items", map[string]interface{}{"items": []interface{}{true, invalid}}},
		{"homogeneous items", map[string]interface{}{"items": invalid}},
		{"contains", map[string]interface{}{"contains": invalid}},
		{"not", map[string]interface{}{"not": invalid}},
		{"allOf", map[string]interface{}{"allOf": []interface{}{true, invalid}}},
		{"anyOf", map[string]interface{}{"anyOf": []interface{}{false, invalid}}},
		{"oneOf", map[string]interface{}{"oneOf": []interface{}{false, invalid}}},
		{"definitions", map[string]interface{}{"definitions": map[string]interface{}{"def": invalid}}},
		{"$defs", map[string]interface{}{"$defs": map[string]interface{}{"def": invalid}}},
		{"schema dependency", map[string]interface{}{"dependencies": map[string]interface{}{"field": invalid}}},
		{"if", map[string]interface{}{"if": invalid}},
		{"then", map[string]interface{}{"if": true, "then": invalid}},
		{"else", map[string]interface{}{"if": false, "else": invalid}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, warnings, err := NormalizeOpenAIJSONSchema(test.schema)
			rejection, ok := errors.AsType[*providererrors.UnsupportedFunctionalityError](err)
			if !ok || rejection.Functionality != "JSON Schema propertyNames that does not use a string schema" || got != nil || len(warnings) != 0 {
				t.Fatalf("normalization = (%#v, %+v, %v), want unsupported propertyNames error only", got, warnings, err)
			}
		})
	}

	raw := json.RawMessage(`{"type":"object","properties":{"field":{"propertyNames":false}}}`)
	got, warnings, err := NormalizeOpenAISchemaValue(raw)
	rejection, ok := errors.AsType[*providererrors.UnsupportedFunctionalityError](err)
	if !ok || rejection.Functionality != "JSON Schema propertyNames that does not use a string schema" || got != nil || len(warnings) != 0 {
		t.Fatalf("raw normalization = (%#v, %+v, %v), want unsupported propertyNames error only", got, warnings, err)
	}
}

func TestOpenAISchemaRootReferenceFallbacks(t *testing.T) {
	for _, test := range []struct {
		name  string
		allOf []interface{}
	}{
		{"boolean schema", []interface{}{true}},
		{"reference with sibling", []interface{}{map[string]interface{}{"$ref": "#/definitions/local", "type": "object"}}},
		{"single non-reference schema", []interface{}{map[string]interface{}{"type": "object"}}},
		{"external reference", []interface{}{map[string]interface{}{"$ref": "https://schema.example/schema.json"}}},
		{"unresolved local reference", []interface{}{map[string]interface{}{"$ref": "#/$defs/missing"}}},
		{"boolean local definition", []interface{}{map[string]interface{}{"$ref": "#/$defs/always"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			schema := map[string]interface{}{"allOf": test.allOf, "$defs": map[string]interface{}{"always": true}}
			got, warnings, err := NormalizeOpenAIJSONSchema(schema)
			if err != nil || len(warnings) != 0 || !reflect.DeepEqual(got, schema) {
				t.Fatalf("normalization = (%#v, %+v, %v), want original schema", got, warnings, err)
			}
		})
	}
	want := map[string]interface{}{
		"type": "object", "description": "outer",
		"$defs": map[string]interface{}{"name/with~escape": map[string]interface{}{"type": "object", "description": "inner"}},
	}
	schema := map[string]interface{}{
		"allOf":       []interface{}{map[string]interface{}{"$ref": "#/$defs/name~1with~0escape"}},
		"description": "outer", "$defs": want["$defs"],
	}
	got, warnings, err := NormalizeOpenAIJSONSchema(schema)
	if err != nil || len(warnings) != 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("normalization = (%#v, %+v, %v), want %#v", got, warnings, err, want)
	}
	if _, present := schema["allOf"]; !present {
		t.Fatal("normalization changed input")
	}
}

func TestOpenAISchemaPassesThroughEmptyOrBooleanRepresentations(t *testing.T) {
	for _, input := range []interface{}{map[string]interface{}(nil), json.RawMessage(`true`), json.RawMessage(`false`)} {
		got, warnings, err := NormalizeOpenAISchemaValue(input)
		if err != nil || len(warnings) != 0 || !reflect.DeepEqual(got, input) {
			t.Errorf("normalization of %#v = (%#v, %+v, %v)", input, got, warnings, err)
		}
	}
}
