package codemode

import "testing"

func TestR108kindsCodemodeWalkersAcceptEveryKind(t *testing.T) {
	r108kindsRun(t, "readInterruptValue", 600, func(v interface{}) interface{} {
		return []interface{}{
			readInterruptValue(v, ContinuationSecurityOptions{}),
			readInterruptValue(map[string]interface{}{"type": "json", "value": map[string]interface{}{"type": "text", "value": v}}, ContinuationSecurityOptions{}),
		}
	})
	r108kindsRun(t, "jsOrderedExample", 600, func(v interface{}) interface{} {
		return []interface{}{jsOrderedExample(v), jsOrderedExample(map[string]interface{}{"a": v, "b": []interface{}{v, v}})}
	})
}
