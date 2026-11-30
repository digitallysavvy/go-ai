package schema

import "testing"

func TestR108kindsSchemaWalkersAcceptEveryKind(t *testing.T) {
	sch := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"x": map[string]interface{}{"type": "object", "default": map[string]interface{}{"d": 1}},
			"y": map[string]interface{}{"type": "array", "uniqueItems": true, "items": map[string]interface{}{}},
			"z": map[string]interface{}{"default": 1},
		},
		"additionalProperties": map[string]interface{}{},
	}
	inputs := func(v interface{}) []interface{} {
		return []interface{}{
			map[string]interface{}{"x": v, "y": []interface{}{v, v}, "q": v},
			[]interface{}{v, v},
			v,
		}
	}
	r108kindsRun(t, "ApplyDefaults", 600, func(v interface{}) interface{} {
		var out []interface{}
		for _, in := range inputs(v) {
			out = append(out, ApplyDefaults(in, NewSimpleJSONSchema(sch)))
		}
		return out
	})
	r108kindsRun(t, "validateJSONSchemaValue", 600, func(v interface{}) interface{} {
		var out []string
		for _, in := range inputs(v) {
			out = append(out, r108kindsRender(validateJSONSchemaValue(in, sch, "$")))
		}
		return out
	})
	r108kindsRun(t, "cloneJSONValue", 600, func(v interface{}) interface{} {
		var out []interface{}
		for _, in := range inputs(v) {
			out = append(out, cloneJSONValue(in))
		}
		return out
	})
	r108kindsRun(t, "canonicalUniqueItemsKey", 600, func(v interface{}) interface{} {
		var out []string
		for _, in := range inputs(v) {
			k, err := canonicalUniqueItemsKey(in)
			out = append(out, k, r108kindsRender(err))
		}
		return out
	})
}
