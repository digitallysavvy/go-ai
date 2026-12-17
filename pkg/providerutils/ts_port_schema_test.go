package providerutils_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ported from packages/provider-utils/src/schema.test.ts. The Go counterpart of
// zodSchema(z.object(...)).jsonSchema is ai.SchemaFor[T]() for a struct type T
// (JSON Schema from struct tags: jsonschema:"description=...", validate:"oneof=...").
// Go idiom for every case here: the TS expectation is compared as a decoded
// JSON value (the TS snapshot sorts keys, toStrictEqual ignores key order),
// including the TS "$schema": "http://json-schema.org/draft-07/schema#"
// member at the root, which SchemaFor writes as zodSchema does
// (TestTSPortSchemaDraft07Marker). A TS optional field is a Go field with
// omitempty (not required).

func tsPortSchemaOf[T any](t *testing.T) map[string]any {
	t.Helper()
	data, ok, err := schema.MarshalSchema(ai.SchemaFor[T]())
	if err != nil || !ok {
		t.Fatalf("MarshalSchema(SchemaFor[%T]) = %s, %v, %v", *new(T), data, ok, err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("schema is not a JSON object: %v", err)
	}
	return out
}

func tsPortWantJSON(t *testing.T, got map[string]any, want string) {
	t.Helper()
	var w map[string]any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad want: %v", err)
	}
	if !reflect.DeepEqual(got, w) {
		g, _ := json.Marshal(got)
		t.Fatalf("schema = %s\nwant   = %s", g, want)
	}
}

type tsPortSimple struct {
	Text   string  `json:"text"`
	Number float64 `json:"number"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should create a schema with simple types
func TestTSPortSchemaSimpleTypes(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortSimple](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {"number": {"type": "number"}, "text": {"type": "string"}},
	  "required": ["text", "number"],
	  "type": "object"}`)
}

type tsPortOptional struct {
	Required string `json:"required"`
	Optional string `json:"optional,omitempty"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support optional fields in object
func TestTSPortSchemaOptionalFields(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortOptional](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {"optional": {"type": "string"}, "required": {"type": "string"}},
	  "required": ["required"],
	  "type": "object"}`)
}

type tsPortOptionalDescribed struct {
	Required string `json:"required" jsonschema:"description=Required description"`
	Optional string `json:"optional,omitempty" jsonschema:"description=Optional description"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support optional fields with descriptions in object
func TestTSPortSchemaOptionalFieldsWithDescriptions(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortOptionalDescribed](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {
	    "optional": {"description": "Optional description", "type": "string"},
	    "required": {"description": "Required description", "type": "string"}},
	  "required": ["required"],
	  "type": "object"}`)
}

type tsPortArrays struct {
	Items []string `json:"items"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support arrays
func TestTSPortSchemaArrays(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortArrays](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {"items": {"items": {"type": "string"}, "type": "array"}},
	  "required": ["items"],
	  "type": "object"}`)
}

type tsPortOptionalArrays struct {
	Items []string `json:"items,omitempty"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support optional arrays
func TestTSPortSchemaOptionalArrays(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortOptionalArrays](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {"items": {"items": {"type": "string"}, "type": "array"}},
	  "type": "object"}`)
}

type tsPortRequiredEnum struct {
	Type string `json:"type" validate:"oneof=a b c"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support required enums
func TestTSPortSchemaRequiredEnums(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortRequiredEnum](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {"type": {"enum": ["a", "b", "c"], "type": "string"}},
	  "required": ["type"],
	  "type": "object"}`)
}

type tsPortOptionalEnum struct {
	Type string `json:"type,omitempty" validate:"oneof=a b c"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should support optional enums
func TestTSPortSchemaOptionalEnums(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortOptionalEnum](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {"type": {"enum": ["a", "b", "c"], "type": "string"}},
	  "type": "object"}`)
}

type tsPortDuplicate struct {
	Group1 []tsPortSimple `json:"group1"`
	Group2 []tsPortSimple `json:"group2"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should duplicate referenced schemas (and not use references) by default
func TestTSPortSchemaDuplicatesReferencedSchemas(t *testing.T) {
	inner := `{"additionalProperties": false,
	  "properties": {"number": {"type": "number"}, "text": {"type": "string"}},
	  "required": ["text", "number"], "type": "object"}`
	tsPortWantJSON(t, tsPortSchemaOf[tsPortDuplicate](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {
	    "group1": {"items": `+inner+`, "type": "array"},
	    "group2": {"items": `+inner+`, "type": "array"}},
	  "required": ["group1", "group2"],
	  "type": "object"}`)
}

type tsPortCategory struct {
	Name          string           `json:"name"`
	Subcategories []tsPortCategory `json:"subcategories"`
}
type tsPortCategoryRoot struct {
	Category tsPortCategory `json:"category"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > json schema conversion > should use recursive references with z.lazy when useReferences is true
func TestTSPortSchemaRecursiveReferences(t *testing.T) {
	// Go idiom: there is no useReferences option; a recursive struct type always
	// gets definitions and $ref, which is the TS useReferences: true output.
	tsPortWantJSON(t, tsPortSchemaOf[tsPortCategoryRoot](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "definitions": {"__schema0": {
	    "additionalProperties": false,
	    "properties": {
	      "name": {"type": "string"},
	      "subcategories": {"items": {"$ref": "#/definitions/__schema0"}, "type": "array"}},
	    "required": ["name", "subcategories"],
	    "type": "object"}},
	  "properties": {"category": {"$ref": "#/definitions/__schema0"}},
	  "required": ["category"],
	  "type": "object"}`)
}

// TS: packages/provider-utils/src/schema.test.ts :: asSchema > should create an object schema when no schema is provided
func TestTSPortSchemaAsSchemaUndefined(t *testing.T) {
	// Go idiom: asSchema(undefined) is the schema a function tool without
	// Parameters gets from tool.ResolveToolSchemas.
	resolved := tool.ResolveToolSchemas([]types.Tool{{Name: "no_args"}})
	data, err := json.Marshal(resolved[0].Parameters)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"type":"object","properties":{},"additionalProperties":false}` {
		t.Fatalf("Parameters = %s", data)
	}
}

type tsPortBound struct {
	Items []string `json:"items" validate:"max=2,dive,min=5"`
}
type tsPortLength struct {
	Items []string `json:"items" validate:"len=2,dive,min=5"`
}

// TS: packages/provider-utils/src/schema.test.ts :: zodSchema > zod/v4 > output validation > should reject an array exceeding its %s bound before validating elements
func TestTSPortSchemaArrayBoundBeforeElements(t *testing.T) {
	// Go idiom: the element check is validate:"dive,min=5", which would fail
	// for every element ("a", "b", "c"); TS counts calls of a superRefine
	// callback (vi.fn), Go asserts that no element failure is reported. The TS
	// issue code too_big is the Go 'max' / 'len' tag; the path is the field.
	for name, typ := range map[string]reflect.Type{"max": reflect.TypeOf(tsPortBound{}), "length": reflect.TypeOf(tsPortLength{})} {
		t.Run(name, func(t *testing.T) {
			err := schema.NewStructSchema(typ).Validate(map[string]any{"items": []any{"a", "b", "c"}})
			if err == nil {
				t.Fatal("Validate = nil, want an error")
			}
			text := err.Error()
			wantTag := map[string]string{"max": "'max' tag", "length": "'len' tag"}[name]
			if !strings.Contains(text, "'Items' failed on the "+wantTag) {
				t.Fatalf("error = %q, want a failure of the items bound (%s)", text, wantTag)
			}
			if strings.Contains(text, "Items[") {
				t.Fatalf("error = %q, want no element failure (elements validated after the bound failed)", text)
			}
		})
	}
}

// Was red under tsportred until the core merge taught SchemaFor "const"
// (validate:"eq=") and "propertyNames" for maps. The directives for these two
// TS cases sit on pkg/ai TestTSPortCore24SchemaLiteralAndEnum and
// TestTSPortCore24SchemaRecordValueSchemas; these tests read the same schema
// through providerutils.
type tsPortLiteralEnum struct {
	Text   string `json:"text" validate:"eq=hello"`
	Number string `json:"number" validate:"oneof=one two three"`
}

// TS case: zodSchema > zod/v4 > json schema conversion > .literal and .enum.
func TestTSPortSchemaLiteralAndEnum(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortLiteralEnum](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {
	    "number": {"enum": ["one", "two", "three"], "type": "string"},
	    "text": {"const": "hello", "type": "string"}},
	  "required": ["text", "number"],
	  "type": "object"}`)
}

type tsPortRecord struct {
	Values map[string]string `json:"values"`
}

// TS case: zodSchema > zod/v4 > json schema conversion > should preserve record value schemas.
func TestTSPortSchemaRecordValueSchemas(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortRecord](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "type": "object",
	  "additionalProperties": false,
	  "properties": {"values": {
	    "type": "object",
	    "propertyNames": {"type": "string"},
	    "additionalProperties": {"type": "string"}}},
	  "required": ["values"]}`)
}

type tsPortNullable struct {
	Location *string `json:"location"`
}

// Same TS case as pkg/ai TestTSPortCore24SchemaNullable, which carries its
// directive (zodSchema > zod/v4 > json schema conversion > should support
// nullable). SchemaFor writes a nullable scalar as type [T, "null"] and the
// field as required, as zod does.
func TestTSPortSchemaNullable(t *testing.T) {
	tsPortWantJSON(t, tsPortSchemaOf[tsPortNullable](t), `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "additionalProperties": false,
	  "properties": {"location": {"type": ["string", "null"]}},
	  "required": ["location"],
	  "type": "object"}`)
}

// SchemaFor writes the $schema member at the root, as zodSchema writes
// "http://json-schema.org/draft-07/schema#" in every case. No TS directive:
// it is the member every ported case above also asserts.
func TestTSPortSchemaDraft07Marker(t *testing.T) {
	got := tsPortSchemaOf[tsPortSimple](t)
	if got["$schema"] != "http://json-schema.org/draft-07/schema#" {
		t.Fatalf("$schema = %v, want http://json-schema.org/draft-07/schema#", got["$schema"])
	}
}
