package tool

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The Anthropic sanitizer is the Go entry point that closes object schemas.
func TestCodexPutilsSchemaClosure(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
	}{
		// TS: packages/provider-utils/src/add-additional-properties-to-json-schema.test.ts :: addAdditionalPropertiesToJsonSchema > adds additionalProperties: false to objects recursively
		{"NestedObjects",
			`{"type":"object","properties":{"user":{"type":"object","properties":{"name":{"type":"string"}}},"age":{"type":"number"}}}`,
			`{"type":"object","additionalProperties":false,"properties":{"user":{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"}}},"age":{"type":"number"}}}`},
		// TS: packages/provider-utils/src/add-additional-properties-to-json-schema.test.ts :: addAdditionalPropertiesToJsonSchema > adds additionalProperties: false to objects inside arrays
		{"ArrayItems",
			`{"type":"object","properties":{"ingredients":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"amount":{"type":"string"}},"required":["name","amount"]}}},"required":["ingredients"]}`,
			`{"type":"object","additionalProperties":false,"properties":{"ingredients":{"type":"array","items":{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"},"amount":{"type":"string"}},"required":["name","amount"]}}},"required":["ingredients"]}`},
		// TS: packages/provider-utils/src/add-additional-properties-to-json-schema.test.ts :: addAdditionalPropertiesToJsonSchema > adds additionalProperties: false when type is a union that includes "object"
		{"ObjectUnion",
			`{"type":"object","properties":{"response":{"type":["object","null"],"properties":{"name":{"type":"string"}}}}}`,
			`{"type":"object","additionalProperties":false,"properties":{"response":{"type":["object","null"],"additionalProperties":false,"properties":{"name":{"type":"string"}}}}}`},
		// TS: packages/provider-utils/src/add-additional-properties-to-json-schema.test.ts :: addAdditionalPropertiesToJsonSchema > adds additionalProperties: false to objects inside anyOf
		{"AnyOf",
			`{"type":"object","properties":{"response":{"anyOf":[{"type":"object","properties":{"name":{"type":"string"}}},{"type":"object","properties":{"amount":{"type":"string"}}}]}}}`,
			`{"type":"object","additionalProperties":false,"properties":{"response":{"anyOf":[{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"}}},{"type":"object","additionalProperties":false,"properties":{"amount":{"type":"string"}}}]}}}`},
		// TS: packages/provider-utils/src/add-additional-properties-to-json-schema.test.ts :: addAdditionalPropertiesToJsonSchema > adds additionalProperties: false to objects inside allOf
		{"AllOf",
			`{"type":"object","properties":{"response":{"allOf":[{"type":"object","properties":{"name":{"type":"string"}}},{"type":"object","properties":{"age":{"type":"number"}}}]}}}`,
			`{"type":"object","additionalProperties":false,"properties":{"response":{"allOf":[{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"}}},{"type":"object","additionalProperties":false,"properties":{"age":{"type":"number"}}}]}}}`},
		// TS: packages/provider-utils/src/add-additional-properties-to-json-schema.test.ts :: addAdditionalPropertiesToJsonSchema > adds additionalProperties: false to object schemas inside definitions (refs)
		{"Definitions",
			`{"type":"object","properties":{"node":{"$ref":"#/definitions/Node"}},"definitions":{"Node":{"type":"object","properties":{"value":{"type":"string"},"next":{"$ref":"#/definitions/Node"}}}}}`,
			`{"type":"object","additionalProperties":false,"properties":{"node":{"$ref":"#/definitions/Node"}},"definitions":{"Node":{"type":"object","additionalProperties":false,"properties":{"value":{"type":"string"},"next":{"$ref":"#/definitions/Node"}}}}}`},
		// TS: packages/provider-utils/src/add-additional-properties-to-json-schema.test.ts :: addAdditionalPropertiesToJsonSchema > overwrites existing additionalProperties flags
		{"BooleanOverrides",
			`{"type":"object","additionalProperties":true,"properties":{"meta":{"type":"object","additionalProperties":true,"properties":{"id":{"type":"string"}}}}}`,
			`{"type":"object","additionalProperties":false,"properties":{"meta":{"type":"object","additionalProperties":false,"properties":{"id":{"type":"string"}}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input, want map[string]any
			if err := json.Unmarshal([]byte(tc.input), &input); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if got := SanitizeAnthropicSchema(input); !reflect.DeepEqual(got, want) {
				t.Fatalf("schema = %#v, want %#v", got, want)
			}
		})
	}
}
