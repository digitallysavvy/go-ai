//go:build tsportred

package providerutils_test

import "testing"

// Red under tag tsportred (reported, not fixed): the TS expectation of the case
// is asserted in full, $schema aside. SchemaFor writes a nullable field as
// anyOf [T, null] where zod v4 draft-07 conversion writes type [T, "null"].
type tsPortNullable struct {
	Location *string `json:"location"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support nullable
func TestTSPortSchemaNullable(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortNullable](t), `{
	  "additionalProperties": false,
	  "properties": {"location": {"type": ["string", "null"]}},
	  "required": ["location"],
	  "type": "object"}`)
}

// Red: SchemaFor has no way to produce "const" (z.literal); the enum member passes.
type tsPortLiteralEnum struct {
	Text   string `json:"text" validate:"eq=hello"`
	Number string `json:"number" validate:"oneof=one two three"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > .literal and .enum
func TestTSPortSchemaLiteralAndEnum(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortLiteralEnum](t), `{
	  "additionalProperties": false,
	  "properties": {
	    "number": {"enum": ["one", "two", "three"], "type": "string"},
	    "text": {"const": "hello", "type": "string"}},
	  "required": ["text", "number"],
	  "type": "object"}`)
}

// Red: SchemaFor for a map writes additionalProperties only; zod v4 also writes
// propertyNames {type: string}.
type tsPortRecord struct {
	Values map[string]string `json:"values"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should preserve record value schemas
func TestTSPortSchemaRecordValueSchemas(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortRecord](t), `{
	  "type": "object",
	  "additionalProperties": false,
	  "properties": {"values": {
	    "type": "object",
	    "propertyNames": {"type": "string"},
	    "additionalProperties": {"type": "string"}}},
	  "required": ["values"]}`)
}

// Red: SchemaFor writes no $schema member (zodSchema writes
// "http://json-schema.org/draft-07/schema#" in every case). No TS directive:
// it is the member left out of every ported case above.
func TestTSPortSchemaDraft07Marker(t *testing.T) {
	got := tsPortSchemaOf[tsPortSimple](t)
	if got["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Fatalf("$schema = %v, want http://json-schema.org/draft-07/schema#", got["$schema"])
	}
}
