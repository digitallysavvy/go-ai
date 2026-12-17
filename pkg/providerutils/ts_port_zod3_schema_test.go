package providerutils_test

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Ported from packages/provider-utils/src/to-json-schema/zod3-to-json-schema.
// Go idiom for every case here (as in ts_port_schema_test.go): the Go
// counterpart of a zod string/array/object schema is a struct field of
// ai.SchemaFor[T]() with go-playground validate rules and description tags.
// A zod schema can be the root (z.string().min(5)); a Go root must be a struct,
// so the TS expectation is compared to the schema of one field. The TS
// "$schema" member is asserted where a whole root schema is compared (SchemaFor
// writes it at the root only).

func tsPortProp(t *testing.T, root map[string]any, name string) any {
	t.Helper()
	props, _ := root["properties"].(map[string]any)
	p, ok := props[name]
	if !ok {
		t.Fatalf("schema has no property %q: %v", name, root)
	}
	return p
}

func tsPortWantProp(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad want: %v", err)
	}
	if !reflect.DeepEqual(got, w) {
		g, _ := json.Marshal(got)
		t.Fatalf("schema = %s\nwant   = %s", g, want)
	}
}

type tsPortStrMin struct {
	V string `json:"v" validate:"min=5"`
}
type tsPortStrMax struct {
	V string `json:"v" validate:"max=5"`
}
type tsPortStrMinMax struct {
	V string `json:"v" validate:"min=5,max=5"`
}
type tsPortStrLen struct {
	V string `json:"v" validate:"len=15"`
}
type tsPortStrRepeated struct {
	V string `json:"v" validate:"min=1,min=2,max=3,max=4"`
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts :: string > should be possible to describe minimum length of a string
func TestTSPortZod3StringMinLength(t *testing.T) {
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[tsPortStrMin](t), "v"), `{"type":"string","minLength":5}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts :: string > should be possible to describe maximum length of a string
func TestTSPortZod3StringMaxLength(t *testing.T) {
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[tsPortStrMax](t), "v"), `{"type":"string","maxLength":5}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts :: string > should be possible to describe both minimum and maximum length of a string
func TestTSPortZod3StringMinAndMaxLength(t *testing.T) {
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[tsPortStrMinMax](t), "v"), `{"type":"string","minLength":5,"maxLength":5}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts :: string > should be possible to use length constraint
func TestTSPortZod3StringLength(t *testing.T) {
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[tsPortStrLen](t), "v"), `{"type":"string","minLength":15,"maxLength":15}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts :: string > should pick correct value if multiple min/max are present
// Go idiom: z.string().min(1).min(2).max(3).max(4) is the validate rule list
// "min=1,min=2,max=3,max=4" (go-playground itself keeps the last value; the
// schema states the stricter bound, as zod3-to-json-schema does).
func TestTSPortZod3StringMultipleMinMax(t *testing.T) {
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[tsPortStrRepeated](t), "v"), `{"type":"string","minLength":2,"maxLength":3}`)
}

type tsPortTopicItem struct {
	Topic string `json:"topic" description:"The topic of the position"`
}
type tsPortTopics struct {
	Topics []tsPortTopicItem `json:"topics" description:"An array of topics"`
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/zod3-to-json-schema.test.ts :: zod3-to-json-schema > should be possible to use describe on arrays
func TestTSPortZod3DescribeOnArrays(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortTopics](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "type": "object",
	  "required": ["topics"],
	  "properties": {
	    "topics": {
	      "type": "array",
	      "items": {
	        "type": "object",
	        "required": ["topic"],
	        "properties": {"topic": {"type": "string", "description": "The topic of the position"}},
	        "additionalProperties": false
	      },
	      "description": "An array of topics"
	    }
	  },
	  "additionalProperties": false
	}`)
}

type tsPortRecurring struct{}
type tsPortDifferentDescriptions struct {
	P1 tsPortRecurring `json:"p1,omitempty" description:"aaaaaaaaa"`
	P2 tsPortRecurring `json:"p2,omitempty" description:"bbbbbbbbb"`
	P3 tsPortRecurring `json:"p3,omitempty" description:"ccccccccc"`
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/zod3-to-json-schema.test.ts :: zod3-to-json-schema > should handle optional schemas with different descriptions
// Not asserted: the object-level description "sssssssss" (a Go root type has
// no tag to carry one) and the $refStrategy:'none' option (SchemaFor inlines a
// repeated type; it uses $ref only for a recursive type).
func TestTSPortZod3OptionalSchemasWithDifferentDescriptions(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortDifferentDescriptions](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {
	    "p1": {"additionalProperties": false, "description": "aaaaaaaaa", "properties": {}, "type": "object"},
	    "p2": {"additionalProperties": false, "description": "bbbbbbbbb", "properties": {}, "type": "object"},
	    "p3": {"additionalProperties": false, "description": "ccccccccc", "properties": {}, "type": "object"}
	  },
	  "type": "object"
	}`)
}

type tsPortDescribed struct {
	V string `json:"v" description:"My neat string"`
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/zod3-to-json-schema.test.ts :: zod3-to-json-schema > should be possible to use description
// Input difference: TS describes a root z.string(); a Go root type cannot carry a
// tag, so the string is a struct field and the schema of that field is compared.
func TestTSPortZod3Description(t *testing.T) {
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[tsPortDescribed](t), "v"), `{"type":"string","description":"My neat string"}`)
}
