package moonshot

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Round 113 integrator: the MFJS node budget fails closed only for a schema
// that repeats shared subschemas; a large plain schema normalizes as at
// 489b7b995 (same result as without the budget).
func TestR113integMFJSBudgetKeepsLargePlainSchemas(t *testing.T) {
	props := map[string]interface{}{}
	for i := 0; i < 300; i++ {
		props[fmt.Sprintf("p%03d", i)] = map[string]interface{}{"type": "string"}
	}
	schema := map[string]interface{}{"type": "object", "properties": props}
	want, err := NormalizeJSONSchemaForMFJS(schema)
	if err != nil {
		t.Fatal(err)
	}
	old := mfjsMaxWork
	mfjsMaxWork = 100
	defer func() { mfjsMaxWork = old }()
	got, err := NormalizeJSONSchemaForMFJS(schema)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("plain schema of 600 nodes over a budget of 100: err %v, equal %v", err, reflect.DeepEqual(got, want))
	}
	if _, err := NormalizeJSONSchemaForMFJS(r113dagSchema(30)); err == nil || !strings.Contains(err.Error(), "too many times") {
		t.Fatalf("shared schema ladder: %v", err)
	}
}
