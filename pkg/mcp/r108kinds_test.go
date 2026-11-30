package mcp

import "testing"

func TestR108kindsHeaderBindingsAcceptEveryKind(t *testing.T) {
	r108kindsRun(t, "GetMCPToolHeaderBindings", 600, func(v interface{}) interface{} {
		var out []string
		for _, in := range []interface{}{
			v,
			map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": v, "b": v, "c": map[string]interface{}{"type": "string", "x-mcp-header": "X-C"}}},
			map[string]interface{}{"properties": map[string]interface{}{"a": map[string]interface{}{"properties": map[string]interface{}{"d": v}}}, "allOf": []interface{}{v, v}},
		} {
			b, err := GetMCPToolHeaderBindings(in)
			out = append(out, r108kindsRender(b), r108kindsRender(err))
		}
		return out
	})
}
