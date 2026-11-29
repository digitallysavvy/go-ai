package middleware

import "testing"

func TestR108kindsDeepMergeProviderOptionsAcceptsEveryKind(t *testing.T) {
	r108kindsRun(t, "deepMergeProviderOptions", 600, func(v interface{}) interface{} {
		base := map[string]interface{}{"o": map[string]interface{}{"k": v, "n": map[string]interface{}{"m": v}}, "p": v}
		over := map[string]interface{}{"o": map[string]interface{}{"k": v, "n": map[string]interface{}{"m": v}}, "p": v}
		return deepMergeProviderOptions(base, over)
	})
}
