//go:build tsportred

package ai

import "testing"

// Red under tsportred: TS zodSchema writes "$schema" in every case; SchemaFor
// writes no $schema member.
func TestTSPortCore24SchemaDraft07Marker(t *testing.T) {
	got := sfSchemaMap[core24Nullable](t)
	if got["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Fatalf("$schema = %v, want http://json-schema.org/draft-07/schema#", got["$schema"])
	}
}
