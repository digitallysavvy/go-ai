package providerutils_test

import "testing"

// Ruling 57 compares the schema providers receive or the constraints it imposes.

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/array.test.ts :: array > should be possible to describe a simple array with any item
func TestCodexPutilsZod3PinAnyArray(t *testing.T) {
	type input struct {
		V []any `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"array","items":{}}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/array.test.ts :: array > should be possible to describe a string array with a minimum length of 1 by using nonempty
func TestCodexPutilsZod3PinNonemptyAnyArray(t *testing.T) {
	type input struct {
		V []any `json:"v" validate:"min=1"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"array","items":{},"minItems":1}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/record.test.ts :: record > should be possible to describe a simple record
func TestCodexPutilsZod3PinRecord(t *testing.T) {
	type input struct {
		V map[string]float64 `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"object","propertyNames":{"type":"string"},"additionalProperties":{"type":"number"}}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/record.test.ts :: record > should be possible to describe a simple record with a branded key
func TestCodexPutilsZod3PinBrandedRecord(t *testing.T) {
	type myBrand string
	type input struct {
		V map[myBrand]float64 `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"object","propertyNames":{"type":"string"},"additionalProperties":{"type":"number"}}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/nullable.test.ts :: nullable > should be possible to properly reference nested nullable primitives
func TestCodexPutilsZod3PinNullableReference(t *testing.T) {
	type input struct {
		One *string `json:"one" jsonschema:"required"`
		Two *string `json:"two" jsonschema:"required"`
	}
	tsPortWantJSON(t, tsPortSchemaOf[input](t), `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"one":{"type":["string","null"]},"two":{"type":["string","null"]}},"required":["one","two"],"additionalProperties":false}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/nullable.test.ts :: nullable > should be possible to properly reference nested nullable primitives #2
func TestCodexPutilsZod3PinNullableObjectReference(t *testing.T) {
	type child struct {
		Three string `json:"three"`
	}
	type input struct {
		One   *child `json:"one" jsonschema:"required"`
		Two   *child `json:"two" jsonschema:"required"`
		Three string `json:"three"`
	}
	tsPortWantJSON(t, tsPortSchemaOf[input](t), `{
		"$schema":"http://json-schema.org/draft-07/schema#", "type":"object", "additionalProperties":false,
		"properties":{
			"one":{"anyOf":[{"type":"object","properties":{"three":{"type":"string"}},"required":["three"],"additionalProperties":false},{"type":"null"}]},
			"two":{"anyOf":[{"type":"object","properties":{"three":{"type":"string"}},"required":["three"],"additionalProperties":false},{"type":"null"}]},
			"three":{"type":"string"}
		},
		"required":["one","two","three"]
	}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/number.test.ts :: number > should be possible to describe positive, negative, nonpositive and nonnegative numbers
func TestCodexPutilsZod3PinFourNumericBounds(t *testing.T) {
	type input struct {
		V float64 `json:"v" validate:"gt=0,lt=0,lte=0,gte=0"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"number","exclusiveMaximum":0,"exclusiveMinimum":0}`)
}
