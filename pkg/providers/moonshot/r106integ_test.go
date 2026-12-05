package moonshot

import (
	"strings"
	"testing"
)

// An acyclic schema nested past the depth cap is reported as too deep, not
// as a reference cycle; a schema holding itself still names the cycle.
func TestR106integNormalizeMFJSDepthCapIsNotACycle(t *testing.T) {
	m := map[string]interface{}{"type": "string"}
	for i := 0; i <= 10000; i++ {
		m = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": m}}
	}
	_, err := NormalizeJSONSchemaForMFJS(m)
	if err == nil || strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), "10000 levels") {
		t.Fatalf("deep schema: err = %v, want the depth cap named", err)
	}
	self := map[string]interface{}{"type": "object"}
	self["properties"] = map[string]interface{}{"me": self}
	_, err = NormalizeJSONSchemaForMFJS(self)
	if err == nil || !strings.Contains(err.Error(), "reference cycle") {
		t.Fatalf("cyclic schema: err = %v, want reference cycle", err)
	}
}
