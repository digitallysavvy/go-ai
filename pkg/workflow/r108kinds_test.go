package workflow

import (
	"fmt"
	"testing"
)

// Round 108: the active-pair key of the serializable input validator must
// accept every kind of Go value a caller can put in the input (round 107 found
// a panic on any pointer). Acyclic values only; the answer must not be a panic.
func TestR108kindsValidateSerializableToolInputAcceptsEveryKind(t *testing.T) {
	loop := map[string]interface{}{"$ref": "#/properties/x"}
	schemas := map[string]map[string]interface{}{
		"empty":    {},
		"any":      {"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{}, "y": map[string]interface{}{}}},
		"object":   {"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "object"}, "y": map[string]interface{}{"type": "array", "items": map[string]interface{}{}}}},
		"string":   {"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "string"}}},
		"anyOf":    {"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"anyOf": []interface{}{map[string]interface{}{"type": "string"}, map[string]interface{}{}}}}},
		"refLoop":  {"type": "object", "properties": map[string]interface{}{"x": loop}},
		"rootRef":  {"$ref": "#"},
		"unevalP":  {"type": "object", "unevaluatedProperties": false, "properties": map[string]interface{}{"x": map[string]interface{}{}}},
		"addl":     {"type": "object", "additionalProperties": map[string]interface{}{"type": "object"}},
		"items":    {"type": "array", "items": map[string]interface{}{"type": "object"}, "uniqueItems": true},
		"unevalI":  {"type": "array", "prefixItems": []interface{}{map[string]interface{}{}}, "unevaluatedItems": map[string]interface{}{"type": "object"}},
		"enumCons": {"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"enum": []interface{}{1, "a"}}, "y": map[string]interface{}{"const": "z"}}},
	}
	for name, sch := range schemas {
		def := SerializableToolDef{Name: "t", Parameters: sch}
		r108kindsRun(t, "validate/"+name, 400, func(v interface{}) interface{} {
			var out []string
			for _, in := range []interface{}{
				map[string]interface{}{"x": v, "y": v},
				[]interface{}{v, v},
				v,
			} {
				res, err := ValidateSerializableToolInput(def, in)
				out = append(out, fmt.Sprint(err), r108kindsRender(res))
			}
			return out
		})
	}
}
