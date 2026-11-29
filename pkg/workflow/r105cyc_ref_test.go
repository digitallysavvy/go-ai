package workflow

import (
	"testing"
	"time"
)

// r105cycRefLoops are schemas whose "$ref" leads back to a schema that is
// being applied to the same value. The walk's depth cap (64) alone would take
// 2^64 steps on the branching ones.
func r105cycRefLoops() map[string]map[string]interface{} {
	self := map[string]interface{}{"$ref": "#"}
	return map[string]map[string]interface{}{
		"allOf two branches": {"allOf": []interface{}{self, self}},
		"anyOf three branches": {"anyOf": []interface{}{self, self, self},
			"oneOf": []interface{}{self, self, self}},
		"not and if":       {"not": self, "if": self, "then": self, "else": self},
		"unevaluatedItems": {"allOf": []interface{}{self, self}, "unevaluatedItems": false, "items": map[string]interface{}{}},
		"unevaluatedProperties": {"allOf": []interface{}{self, self}, "unevaluatedProperties": false,
			"properties": map[string]interface{}{"a": self}},
		"definitions loop": {"$defs": map[string]interface{}{
			"a": map[string]interface{}{"allOf": []interface{}{map[string]interface{}{"$ref": "#/$defs/b"}, map[string]interface{}{"$ref": "#/$defs/b"}}},
			"b": map[string]interface{}{"allOf": []interface{}{map[string]interface{}{"$ref": "#/$defs/a"}, map[string]interface{}{"$ref": "#/$defs/a"}}},
		}, "$ref": "#/$defs/a"},
	}
}

func TestR105cycAjvWalkerTerminatesOnRefLoops(t *testing.T) {
	values := []interface{}{1.0, "x", map[string]interface{}{"a": 1.0}, []interface{}{1.0, 2.0}}
	for name, sch := range r105cycRefLoops() {
		for _, value := range values {
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = collectActionableErrors(value, sch, nil, "data")
			}()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatalf("%s: validating %#v did not finish on a $ref loop", name, value)
			}
		}
	}
}

// A loop does not hide an error the rest of the schema reports.
func TestR105cycAjvWalkerStillReportsErrorsBesideARefLoop(t *testing.T) {
	sch := map[string]interface{}{
		"type":     "object",
		"required": []interface{}{"name"},
		"allOf":    []interface{}{map[string]interface{}{"$ref": "#"}, map[string]interface{}{"$ref": "#"}},
	}
	errs := collectActionableErrors(map[string]interface{}{}, sch, nil, "data")
	if len(errs) == 0 {
		t.Fatal("the missing required property was not reported")
	}
}
