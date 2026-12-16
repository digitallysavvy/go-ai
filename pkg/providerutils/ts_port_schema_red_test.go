//go:build tsportred

package providerutils_test

import "testing"

// Red: SchemaFor writes no $schema member (zodSchema writes
// "http://json-schema.org/draft-07/schema#" in every case). No TS directive:
// it is the member left out of every ported case.
func TestTSPortSchemaDraft07Marker(t *testing.T) {
	got := tsPortSchemaOf[tsPortSimple](t)
	if got["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Fatalf("$schema = %v, want http://json-schema.org/draft-07/schema#", got["$schema"])
	}
}
