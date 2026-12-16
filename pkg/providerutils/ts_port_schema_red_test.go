//go:build tsportred

package providerutils_test

import "testing"

// Red under tag tsportred (reported, not fixed): the TS expectation of the case
// is asserted in full, $schema aside. SchemaFor writes a nullable field as
// anyOf [T, null] where zod v4 draft-07 conversion writes type [T, "null"].
type tsPortNullable struct {
	Location *string `json:"location"`
}

// Same TS case as pkg/ai TestTSPortCore24SchemaNullable (also red under
// tsportred), which carries its directive: zodSchema > zod/v4 > json schema
// conversion > should support nullable.
func TestTSPortSchemaNullable(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortNullable](t), `{
	  "additionalProperties": false,
	  "properties": {"location": {"type": ["string", "null"]}},
	  "required": ["location"],
	  "type": "object"}`)
}

// Red: SchemaFor writes no $schema member (zodSchema writes
// "http://json-schema.org/draft-07/schema#" in every case). No TS directive:
// it is the member left out of every ported case.
func TestTSPortSchemaDraft07Marker(t *testing.T) {
	got := tsPortSchemaOf[tsPortSimple](t)
	if got["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Fatalf("$schema = %v, want http://json-schema.org/draft-07/schema#", got["$schema"])
	}
}
