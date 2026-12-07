package providerutils

import "testing"

// TestR108integOptArrayTypedNilElementIsNull: a typed nil element of a Go
// slice ([]map[string]interface{}{nil}) is JSON null, so an element check
// that rejects null rejects it too (cr-th-W8.md W8-1; TS z.array(z.record())
// rejects a null element). A nullable element check still accepts it.
func TestR108integOptArrayTypedNilElementIsNull(t *testing.T) {
	record := OptArray(OptRecord(nil, nil), 0, -1)
	for _, v := range []interface{}{
		[]map[string]interface{}{nil},
		[]map[string]interface{}{{"a": 1}, nil},
		[]interface{}{map[string]interface{}(nil)},
		[]interface{}{nil},
	} {
		if err := record("$.list", v); err == nil {
			t.Errorf("OptArray(OptRecord) accepted %#v; want the null-element error", v)
		}
	}
	if err := record("$.list", []map[string]interface{}{{"a": 1}, {}}); err != nil {
		t.Errorf("ordinary list rejected: %v", err)
	}
	if err := OptArray(OptNullable(OptRecord(nil, nil)), 0, -1)("$.list", []map[string]interface{}{nil}); err != nil {
		t.Errorf("nullable element rejected a nil element: %v", err)
	}
}
