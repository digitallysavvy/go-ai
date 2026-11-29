package tool

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// r106rtLinkedSchema is a caller's own schema.Schema whose exported fields
// link back to a parent (a cycle unrelated to the JSON Schema it describes).
type r106rtLinkedSchema struct {
	Parent *r106rtLinkedSchema
	Kids   []*r106rtLinkedSchema
}

func (s *r106rtLinkedSchema) Validator() schema.Validator {
	return schema.NewJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"a": map[string]interface{}{"type": "string", "minLength": 2.0}},
	})
}

// A schema value that links to itself through fields the sanitizer never
// reads is still sanitized: only a cycle in the JSON Schema itself is cut.
func TestR106rtSanitizeCustomSchemaWithBackPointer(t *testing.T) {
	root := &r106rtLinkedSchema{}
	root.Kids = []*r106rtLinkedSchema{{Parent: root}}
	root.Parent = root
	got := SanitizeAnthropicSchema(root)
	want := sanitizeAnthropicSchema(root)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SanitizeAnthropicSchema(custom schema) = %#v, want the sanitized map %#v", got, want)
	}
	if _, ok := got.(map[string]interface{}); !ok {
		t.Fatalf("not sanitized: %#v", got)
	}
}

// Legitimately recursive schemas ($ref to a definition that refers to
// itself) and sub-schemas shared twice sanitize exactly as before.
func TestR106rtSanitizeRecursiveAndSharedSchemas(t *testing.T) {
	leaf := map[string]interface{}{"type": "string", "minLength": 2.0, "format": "email"}
	in := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"a": leaf, "b": leaf, "list": map[string]interface{}{"type": "array", "items": leaf},
			"node": map[string]interface{}{"$ref": "#/$defs/Node"},
		},
		"$defs": map[string]interface{}{
			"Node": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"next": map[string]interface{}{"$ref": "#/$defs/Node"},
					"v":    leaf,
				},
			},
		},
	}
	got := SanitizeAnthropicSchema(in)
	want := sanitizeAnthropicSchema(in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
	gb, _ := json.Marshal(got)
	if !json.Valid(gb) || len(gb) < 100 {
		t.Fatalf("odd output %s", gb)
	}
	raw := json.RawMessage(`{"type":"object","properties":{"z":{"type":"string","minLength":1},"a":{"type":"integer"}},"$defs":{"N":{"properties":{"n":{"$ref":"#/$defs/N"}}}}}`)
	if g, w := SanitizeAnthropicSchema(raw), sanitizeAnthropicSchema(raw); !reflect.DeepEqual(g, w) {
		t.Fatalf("raw: got %#v want %#v", g, w)
	}
}
