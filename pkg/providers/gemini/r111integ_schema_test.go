package gemini

import (
	"reflect"
	"testing"
)

// cr-r111-infra T2 (and the sibling mutants of the same shape found when it
// was added): a nil `properties`, `items`, `additionalProperties`, `anyOf` or
// `oneOf` is dropped, never sent as null; a non-nil value of an unexpected
// shape is passed through as TS's rest spread keeps it.
func TestR111integSanitizeSchemaDropsNilMembers(t *testing.T) {
	for _, key := range []string{"properties", "items", "additionalProperties", "anyOf", "oneOf"} {
		got := sanitizeSchemaMap(map[string]interface{}{"type": "object", key: nil})
		if _, ok := got[key]; ok {
			t.Errorf("%s: nil member kept: %#v", key, got)
		}
	}
	for key, v := range map[string]interface{}{
		"properties":           "odd",
		"items":                map[string]interface{}{"type": "string"},
		"additionalProperties": map[string]interface{}{"type": "string"},
		"anyOf":                "odd",
		"oneOf":                "odd",
	} {
		got := sanitizeSchemaMap(map[string]interface{}{"type": "object", key: v})
		if !reflect.DeepEqual(got[key], v) {
			t.Errorf("%s: %#v became %#v", key, v, got[key])
		}
	}
}
