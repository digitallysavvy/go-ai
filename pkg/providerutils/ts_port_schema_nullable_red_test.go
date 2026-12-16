//go:build tsportred

package providerutils_test

import "testing"

type tsPortNullable struct {
	Location *string `json:"location"`
}

// Finding (medium, core area: ai.SchemaFor): TS makes a nullable field
// required with type ["string","null"]; Go makes the *string field optional
// (no "required" entry) and emits anyOf [{string},{null}]. OpenAI strict
// structured output needs every property required, so the difference is
// observable to callers. Run with -tags tsportred.

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support nullable
func TestTSPortSchemaNullable(t *testing.T) {
	// Go idiom: z.string().nullable() is a *string field without omitempty.
	// The TS "$schema" member is not asserted (see ts_port_schema_test.go).
	tsPortWantJSON(t, tsPortSchemaOf[tsPortNullable](t), `{
	  "additionalProperties": false,
	  "properties": {"location": {"type": ["string", "null"]}},
	  "required": ["location"],
	  "type": "object"}`)
}
