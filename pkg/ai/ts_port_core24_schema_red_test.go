//go:build tsportred

package ai

import "testing"

// Red under tsportred (reported for a ruling, not fixed): SchemaFor writes a
// nullable field as anyOf [T, null]; TS zodSchema writes type [T, "null"].
// Existing tests that pin the anyOf shape: pkg/schema TestSchemaForFieldRules
// and the generator in pkg/ai/schema_for_test.go (sfAssertTyped).
type core24Nullable struct {
	Location *string `json:"location"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support nullable
func TestTSPortCore24SchemaNullable(t *testing.T) {
	core24WantSchema[core24Nullable](t, `{
	  "additionalProperties": false,
	  "properties": {"location": {"type": ["string", "null"]}},
	  "required": ["location"],
	  "type": "object"}`)
}

// Red under tsportred: TS zodSchema writes "$schema" in every case; SchemaFor
// writes no $schema member.
func TestTSPortCore24SchemaDraft07Marker(t *testing.T) {
	got := sfSchemaMap[core24Nullable](t)
	if got["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Fatalf("$schema = %v, want http://json-schema.org/draft-07/schema#", got["$schema"])
	}
}
