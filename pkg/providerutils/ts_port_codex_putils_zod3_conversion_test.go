package providerutils_test

import (
	"testing"
	"time"
)

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/array.test.ts :: array > should be possible to describe a simple array
func TestCodexPutilsZod3StringArray(t *testing.T) {
	type input struct {
		V []string `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"array","items":{"type":"string"}}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/array.test.ts :: array > should be possible to describe a string array with a minimum and maximum length
func TestCodexPutilsZod3ArrayRange(t *testing.T) {
	type input struct {
		V []string `json:"v" validate:"min=2,max=4"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"array","items":{"type":"string"},"minItems":2,"maxItems":4}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/array.test.ts :: array > should be possible to describe a string array with an exact length
func TestCodexPutilsZod3ArrayLength(t *testing.T) {
	type input struct {
		V []string `json:"v" validate:"len=5"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"array","items":{"type":"string"},"minItems":5,"maxItems":5}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/number.test.ts :: number > should be possible to describe minimum number
func TestCodexPutilsZod3NumberMin(t *testing.T) {
	type input struct {
		V float64 `json:"v" validate:"min=5"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"number","minimum":5}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/number.test.ts :: number > should be possible to describe maximum number
func TestCodexPutilsZod3NumberMax(t *testing.T) {
	type input struct {
		V float64 `json:"v" validate:"max=5"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"number","maximum":5}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/number.test.ts :: number > should be possible to describe both minimum and maximum number
func TestCodexPutilsZod3NumberRange(t *testing.T) {
	type input struct {
		V float64 `json:"v" validate:"min=5,max=5"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"number","minimum":5,"maximum":5}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/number.test.ts :: number > should be possible to describe an integer
func TestCodexPutilsZod3Integer(t *testing.T) {
	type input struct {
		V int64 `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"integer"}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/object.test.ts :: object > should be possible to use selective partial
func TestCodexPutilsZod3SelectivePartial(t *testing.T) {
	type input struct {
		V struct {
			Foo bool    `json:"foo,omitempty"`
			Bar float64 `json:"bar"`
		} `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"object","properties":{"foo":{"type":"boolean"},"bar":{"type":"number"}},"required":["bar"],"additionalProperties":false}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/optional.test.ts :: Standalone optionals > should not affect object properties
func TestCodexPutilsZod3OptionalProperty(t *testing.T) {
	type input struct {
		V struct {
			MyProperty string `json:"myProperty,omitempty"`
		} `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"object","properties":{"myProperty":{"type":"string"}},"additionalProperties":false}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/optional.test.ts :: Standalone optionals > should work with nested properties as object properties
func TestCodexPutilsZod3NestedOptionalProperty(t *testing.T) {
	type input struct {
		V struct {
			MyProperty struct {
				MyInnerProperty string `json:"myInnerProperty,omitempty"`
			} `json:"myProperty"`
		} `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"object","properties":{"myProperty":{"type":"object","properties":{"myInnerProperty":{"type":"string"}},"additionalProperties":false}},"required":["myProperty"],"additionalProperties":false}`)
}

func TestCodexPutilsZod3PinDate(t *testing.T) {
	type input struct {
		V time.Time `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"string","format":"date-time"}`)
}

func TestCodexPutilsZod3PinNullableString(t *testing.T) {
	type input struct {
		V *string `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":["string","null"]}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parse-def.test.ts :: parseDef > should be possible to use branded string
func TestCodexPutilsZod3ParseNamedString(t *testing.T) {
	type x string
	type input struct {
		V x `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"string"}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/branded.test.ts :: branded > should be possible to use branded string
func TestCodexPutilsZod3NamedString(t *testing.T) {
	type x string
	type input struct {
		V x `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"string"}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/union.test.ts :: union > nullable primitives should come out fine
func TestCodexPutilsZod3UnionNullablePrimitive(t *testing.T) {
	type input struct {
		V *string `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":["string","null"]}`)
}
