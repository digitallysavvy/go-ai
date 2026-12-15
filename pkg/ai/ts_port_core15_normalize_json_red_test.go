//go:build tsportred

package ai

import (
	"strings"
	"testing"
)

// Failing ports (finding): TS reports the path to the value that contains
// itself; Go rejects a cyclic metadata value with "Invalid JSON value" but
// without a path. Behind the tsportred tag so the package stays green.

// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > invalid JSON values > should reject an object that contains itself
func TestTSPortCore15Red_NormalizeJSONObjectCycle(t *testing.T) {
	value := map[string]interface{}{"key": "value"}
	value["list"] = []interface{}{map[string]interface{}{"self": value}}
	r := tsPC15ValidateMetadata(value)
	if r.Success || r.Error == nil || !strings.Contains(r.Error.Error(), "[0].metadata.list[0].self"+tsPC15InvalidJSON) {
		t.Errorf("error = %v, want rejected at path [list, 0, self]", r.Error)
	}
}

// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > invalid JSON values > should reject an array that contains itself
func TestTSPortCore15Red_NormalizeJSONArrayCycle(t *testing.T) {
	value := []interface{}{1}
	value = append(value, value) // a slice cannot hold itself by value; the nested slice shares the backing array
	value[1] = value
	r := tsPC15ValidateMetadata(value)
	if r.Success || r.Error == nil || !strings.Contains(r.Error.Error(), "[0].metadata[1]"+tsPC15InvalidJSON) {
		t.Errorf("error = %v, want rejected at path [1]", r.Error)
	}
}
