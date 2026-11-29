package tui

import "testing"

func TestR108kindsRendererAcceptsEveryKind(t *testing.T) {
	r108kindsRun(t, "prettyJSON", 600, func(v interface{}) interface{} {
		return []string{prettyJSON(v, ""), prettyJSON(map[string]interface{}{"a": v, "b": v}, "  ")}
	})
	r108kindsRun(t, "formatValue", 600, func(v interface{}) interface{} {
		return []string{formatValue(v), formatValue([]interface{}{v, v})}
	})
}
