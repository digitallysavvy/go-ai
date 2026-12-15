package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

// Port of packages/anthropic/src/sanitize-json-schema.test.ts (the Go
// sanitizer is providerutils/tool.SanitizeAnthropicSchema).

// TS: packages/anthropic/src/sanitize-json-schema.test.ts :: sanitizeJsonSchema > recursively sanitizes arrays, definitions, and composition schemas
func TestTSPortSanitizeRecursesArraysDefinitionsAndComposition(t *testing.T) {
	var schema, want interface{}
	if err := json.Unmarshal([]byte(`{"type":"object","$defs":{"PositiveInteger":{"type":"integer","minimum":1}},
	  "properties":{"count":{"$ref":"#/$defs/PositiveInteger"},
	    "tags":{"type":"array","minItems":2,"maxItems":4,"uniqueItems":true,
	      "items":{"anyOf":[{"type":"string","minLength":1},{"type":"number","maximum":10}]}}}}`), &schema); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"$defs":{"PositiveInteger":{"description":"minimum: 1.","type":"integer"}},
	  "additionalProperties":false,
	  "properties":{"count":{"$ref":"#/$defs/PositiveInteger"},
	    "tags":{"description":"min items: 2; max items: 4; unique items: true.",
	      "items":{"anyOf":[{"description":"min length: 1.","type":"string"},{"description":"maximum: 10.","type":"number"}]},
	      "type":"array"}},
	  "type":"object"}`), &want); err != nil {
		t.Fatal(err)
	}
	got := tool.SanitizeAnthropicSchema(schema)
	if !jsonEqual(t, got, want) {
		gb, _ := json.Marshal(got)
		t.Errorf("sanitized = %s", gb)
	}
}
