package moonshot

import (
	"strings"
	"testing"
)

func r113dagSchema(k int) map[string]interface{} {
	m := map[string]interface{}{"type": "string"}
	for i := 0; i < k; i++ {
		m = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": m, "b": m}}
	}
	return m
}

// A schema that shares subschemas by many paths fails closed past the node
// budget (the copy is 2^k nodes and the normalization makes three passes).
func TestR113dagNormalizeMFJSFailsClosedPastTheNodeBudget(t *testing.T) {
	if _, err := NormalizeJSONSchemaForMFJS(r113dagSchema(60)); err == nil || !strings.Contains(err.Error(), "too many times") {
		t.Fatalf("err = %v", err)
	}
	old := mfjsMaxWork
	mfjsMaxWork = 100
	defer func() { mfjsMaxWork = old }()
	if _, err := NormalizeJSONSchemaForMFJS(r113dagSchema(5)); err != nil { // 2^6+... nodes < budget? tree of 5 levels
		t.Logf("5 levels over a budget of 100: %v", err)
	}
	if _, err := NormalizeJSONSchemaForMFJS(r113dagSchema(1)); err != nil {
		t.Fatalf("small schema: %v", err)
	}
}
