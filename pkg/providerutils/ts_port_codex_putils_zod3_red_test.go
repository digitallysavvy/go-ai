//go:build tsportred

package providerutils_test

import (
	"math/big"
	"testing"
)

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/array.test.ts :: array > should be possible to describe a simple array with any item
func TestCodexPutilsZod3RedAnyArray(t *testing.T) {
	type input struct {
		V []any `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"array"}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/array.test.ts :: array > should be possible to describe a string array with a minimum length of 1 by using nonempty
func TestCodexPutilsZod3RedNonemptyAnyArray(t *testing.T) {
	type input struct {
		V []any `json:"v" validate:"min=1"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"array","minItems":1}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/record.test.ts :: record > should be possible to describe a simple record
func TestCodexPutilsZod3RedRecord(t *testing.T) {
	type input struct {
		V map[string]float64 `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"object","additionalProperties":{"type":"number"}}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/record.test.ts :: record > should be possible to describe a simple record with a branded key
func TestCodexPutilsZod3RedBrandedRecord(t *testing.T) {
	type myBrand string
	type input struct {
		V map[myBrand]float64 `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"object","additionalProperties":{"type":"number"}}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/nullable.test.ts :: nullable > should be possible to properly reference nested nullable primitives
func TestCodexPutilsZod3RedNullableReference(t *testing.T) {
	type input struct {
		One *string `json:"one" jsonschema:"required"`
		Two *string `json:"two" jsonschema:"required"`
	}
	tsPortWantJSON(t, tsPortSchemaOf[input](t), `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"one":{"type":["string","null"]},"two":{"$ref":"#/properties/one"}},"required":["one","two"],"additionalProperties":false}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/nullable.test.ts :: nullable > should be possible to properly reference nested nullable primitives #2
func TestCodexPutilsZod3RedNullableObjectReference(t *testing.T) {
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
			"two":{"$ref":"#/properties/one"},
			"three":{"$ref":"#/properties/one/anyOf/0/properties/three"}
		},
		"required":["one","two","three"]
	}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/bigint.test.ts :: bigint > should be possible to use bigint
func TestCodexPutilsZod3RedBigInt(t *testing.T) {
	type input struct {
		V big.Int `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"integer","format":"int64"}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/number.test.ts :: number > should be possible to describe positive, negative, nonpositive and nonnegative numbers
func TestCodexPutilsZod3RedFourNumericBounds(t *testing.T) {
	type input struct {
		V float64 `json:"v" validate:"gt=0,lt=0,lte=0,gte=0"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"number","minimum":0,"maximum":0,"exclusiveMaximum":0,"exclusiveMinimum":0}`)
}
