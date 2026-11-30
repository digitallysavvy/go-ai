package registry

import "testing"

func TestR108kindsCloneMapAcceptsEveryKind(t *testing.T) {
	r108kindsRun(t, "cloneMap", 600, func(v interface{}) interface{} {
		return cloneMap(map[string]interface{}{"a": v, "b": v, "n": map[string]interface{}{"c": v}})
	})
}
