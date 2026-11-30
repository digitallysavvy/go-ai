package fx

import "testing"

func TestR108kindsJSONValueAcceptsEveryKind(t *testing.T) {
	r108kindsRun(t, "jsonValue", 600, func(v interface{}) interface{} {
		return []string{string(jsonValue(v)), string(jsonValue(map[string]interface{}{"a": v, "b": v}))}
	})
}
