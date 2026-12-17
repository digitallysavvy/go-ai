package ai

import (
	"encoding/json"
	"reflect"
	"testing"
)

// core24WantSchema compares SchemaFor[T]'s wire JSON Schema (the schema sent to
// providers) with the schema the TS case expects, as decoded JSON.
func core24WantSchema[T any](t *testing.T, want string) {
	t.Helper()
	gotBytes, err := json.Marshal(sfSchemaMap[T](t))
	if err != nil {
		t.Fatal(err)
	}
	var got, w interface{}
	if err := json.Unmarshal(gotBytes, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, w) {
		t.Fatalf("schema = %s\nwant   = %s", gotBytes, want)
	}
}

type core24LiteralEnum struct {
	Text   string `json:"text" validate:"eq=hello"`
	Number string `json:"number" validate:"oneof=one two three"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > .literal and .enum
func TestTSPortCore24SchemaLiteralAndEnum(t *testing.T) {
	core24WantSchema[core24LiteralEnum](t, `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {
	    "number": {"enum": ["one", "two", "three"], "type": "string"},
	    "text": {"const": "hello", "type": "string"}},
	  "required": ["text", "number"],
	  "type": "object"}`)
}

type core24Record struct {
	Values map[string]string `json:"values"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should preserve record value schemas
func TestTSPortCore24SchemaRecordValueSchemas(t *testing.T) {
	core24WantSchema[core24Record](t, `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "type": "object",
	  "additionalProperties": false,
	  "properties": {"values": {
	    "type": "object",
	    "propertyNames": {"type": "string"},
	    "additionalProperties": {"type": "string"}}},
	  "required": ["values"]}`)
}

// The literal also validates: a reply with another value is rejected.
func TestTSPortCore24SchemaLiteralValidates(t *testing.T) {
	if err := sfValid[core24LiteralEnum](t, `{"text":"hello","number":"one"}`); err != nil {
		t.Fatalf("valid document rejected: %v", err)
	}
	if err := sfValid[core24LiteralEnum](t, `{"text":"bye","number":"one"}`); err == nil {
		t.Fatal("document with a value other than the literal accepted")
	}
}

// core24Nullable is TS z.object({ location: z.string().nullable() }).
type core24Nullable struct {
	Location *string `json:"location"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support nullable
func TestTSPortCore24SchemaNullable(t *testing.T) {
	core24WantSchema[core24Nullable](t, `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {"location": {"type": ["string", "null"]}},
	  "required": ["location"],
	  "type": "object"}`)
}

// TS zodSchema writes "$schema" at the root in every case (each snapshot of
// schema.test.ts); SchemaFor writes it too. No TS directive: it is the member
// every ported case above asserts.
func TestTSPortCore24SchemaDraft07Marker(t *testing.T) {
	got := sfSchemaMap[core24Nullable](t)
	if got["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Fatalf("$schema = %v, want http://json-schema.org/draft-07/schema#", got["$schema"])
	}
}
