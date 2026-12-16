package anthropic

import (
	"fmt"
	"testing"
)

// Ports of packages/anthropic/src/supports-native-structured-output-schema.test.ts.
// Schemas are JSON-schema maps; the TS helpers strings / optionalObject are
// reproduced as tsNSStrings / tsNSOptionalObject.

type tsNSObj = map[string]interface{}

func tsNSStrings(count int, prefix string) tsNSObj {
	m := tsNSObj{}
	for i := 0; i < count; i++ {
		m[fmt.Sprintf("%s%d", prefix, i)] = tsNSObj{"type": "string"}
	}
	return m
}

func tsNSOptionalObject(count int, prefix string) tsNSObj {
	return tsNSObj{"type": "object", "properties": tsNSStrings(count, prefix), "additionalProperties": false}
}

func tsNSExpect(t *testing.T, schema tsNSObj, want bool) {
	t.Helper()
	if got := SupportsNativeStructuredOutputSchema(schema); got != want {
		t.Errorf("SupportsNativeStructuredOutputSchema = %v, want %v", got, want)
	}
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > accepts many required properties
func TestTSPortNativeSchemaAcceptsManyRequired(t *testing.T) {
	props := tsNSStrings(60, "f")
	req := make([]interface{}, 0, 60)
	for i := 0; i < 60; i++ {
		req = append(req, fmt.Sprintf("f%d", i))
	}
	tsNSExpect(t, tsNSObj{"type": "object", "properties": props, "required": req, "additionalProperties": false}, true)
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > rejects self-referencing schemas
func TestTSPortNativeSchemaRejectsSelfReference(t *testing.T) {
	tsNSExpect(t, tsNSObj{
		"type":       "object",
		"properties": tsNSObj{"root": tsNSObj{"$ref": "#/$defs/node"}},
		"$defs": tsNSObj{"node": tsNSObj{
			"type":       "object",
			"properties": tsNSObj{"children": tsNSObj{"items": tsNSObj{"$ref": "#/$defs/node"}}},
		}},
	}, false)
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > open objects > rejects %s
func TestTSPortNativeSchemaRejectsOpenObjects(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field tsNSObj
	}{
		{"a map", tsNSObj{"type": "object", "additionalProperties": tsNSObj{"type": "number"}}},
		{"additionalProperties: true", tsNSObj{"type": "object", "additionalProperties": true}},
		{"a free-form object", tsNSObj{"type": "object"}},
		{"patternProperties", tsNSObj{"type": "object", "patternProperties": tsNSObj{"^x-": tsNSObj{"type": "string"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tsNSExpect(t, tsNSObj{"type": "object", "properties": tsNSObj{"field": tc.field}, "required": []interface{}{"field"}, "additionalProperties": false}, false)
		})
	}
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > open objects > rejects an open object reached through a $ref
func TestTSPortNativeSchemaRejectsOpenObjectViaRef(t *testing.T) {
	tsNSExpect(t, tsNSObj{
		"type":                 "object",
		"properties":           tsNSObj{"scores": tsNSObj{"$ref": "#/$defs/Scores"}},
		"required":             []interface{}{"scores"},
		"additionalProperties": false,
		"$defs":                tsNSObj{"Scores": tsNSObj{"type": "object", "additionalProperties": tsNSObj{"type": "number"}}},
	}, false)
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > optional properties > accepts 10 optional properties
func TestTSPortNativeSchemaAccepts10Optional(t *testing.T) {
	tsNSExpect(t, tsNSOptionalObject(10, "f"), true)
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > optional properties > rejects 11 optional properties
func TestTSPortNativeSchemaRejects11Optional(t *testing.T) {
	tsNSExpect(t, tsNSOptionalObject(11, "f"), false)
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > optional properties > counts optional properties across nested objects
func TestTSPortNativeSchemaCountsNestedOptional(t *testing.T) {
	tsNSExpect(t, tsNSObj{
		"type":                 "object",
		"properties":           tsNSObj{"a": tsNSObj{"type": "string"}, "nested": tsNSOptionalObject(10, "f")},
		"required":             []interface{}{"nested"},
		"additionalProperties": false,
	}, false)
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > optional properties > counts optional properties in array items and union branches
func TestTSPortNativeSchemaCountsArrayAndUnionOptional(t *testing.T) {
	tsNSExpect(t, tsNSObj{
		"type": "object",
		"properties": tsNSObj{
			"items": tsNSObj{"type": "array", "items": tsNSOptionalObject(5, "i")},
			"union": tsNSObj{"anyOf": []interface{}{tsNSOptionalObject(3, "a"), tsNSOptionalObject(3, "b")}},
		},
		"required":             []interface{}{"items", "union"},
		"additionalProperties": false,
	}, false)
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > optional properties > counts a referenced definition at every use
func TestTSPortNativeSchemaCountsReferencedDefinitionPerUse(t *testing.T) {
	schema := func(count int) tsNSObj {
		return tsNSObj{
			"type":                 "object",
			"properties":           tsNSObj{"x": tsNSObj{"$ref": "#/$defs/D"}, "y": tsNSObj{"$ref": "#/$defs/D"}},
			"required":             []interface{}{"x", "y"},
			"additionalProperties": false,
			"$defs":                tsNSObj{"D": tsNSOptionalObject(count, "d")},
		}
	}
	tsNSExpect(t, schema(5), true)
	tsNSExpect(t, schema(6), false)
}

// TS: packages/anthropic/src/supports-native-structured-output-schema.test.ts :: supportsNativeStructuredOutputSchema > optional properties > ignores definitions that are never referenced
func TestTSPortNativeSchemaIgnoresUnreferencedDefinitions(t *testing.T) {
	tsNSExpect(t, tsNSObj{
		"type":                 "object",
		"properties":           tsNSObj{"answer": tsNSObj{"type": "string"}},
		"required":             []interface{}{"answer"},
		"additionalProperties": false,
		"$defs":                tsNSObj{"Unused": tsNSOptionalObject(30, "u")},
	}, true)
}
