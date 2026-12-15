package gemini

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ports of packages/google/src/google-json-accumulator.test.ts cases that no
// existing Go test covers. TS PartialArg { nullValue: {} | null } is
// PartialArg.HasNullValue in Go.

// accumulateEach feeds every arg as its own chunk (the TS `accumulate` helper
// of "array index bounds") and returns the final JSON and the streamed text
// plus the closing delta.
func accumulateEach(args []PartialArg) (finalJSON, text string) {
	chunks := make([][]PartialArg, len(args))
	for i, a := range args {
		chunks[i] = []PartialArg{a}
	}
	text, finalJSON = accumulateChunks(chunks)
	return finalJSON, text
}

func TestTSPortGoogleAccumulatorFlatAndTerminators(t *testing.T) {
	tests := []struct {
		name, key string
		run       func(t *testing.T)
	}{
		// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should close a continued string on its final chunk
		{"final chunk", "692fd611d403", func(t *testing.T) {
			acc := NewGoogleJSONAccumulator()
			acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.location", StringValue: strPtr("Bos"), WillContinue: boolPtr(true)}})
			r := acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.location", StringValue: strPtr("ton")}})
			assert.Equal(t, `ton"`, r.TextDelta)
			_, closing := acc.Finalize()
			assert.Equal(t, `}`, closing)
		}},
		// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should close a continued string on an empty final chunk
		{"empty final chunk", "8c36bbcc18ca", func(t *testing.T) {
			acc := NewGoogleJSONAccumulator()
			acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.location", StringValue: strPtr("Boston"), WillContinue: boolPtr(true)}})
			r := acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.location", StringValue: strPtr("")}})
			assert.Equal(t, `"`, r.TextDelta)
			_, closing := acc.Finalize()
			assert.Equal(t, `}`, closing)
		}},
		// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > empty containers > should close a continued string on a string terminator
		{"string terminator", "ccef31c9c4d8", func(t *testing.T) {
			acc := NewGoogleJSONAccumulator()
			acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.location", StringValue: strPtr("Boston"), WillContinue: boolPtr(true)}})
			r := acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.location"}})
			assert.Equal(t, `"`, r.TextDelta)
			_, closing := acc.Finalize()
			assert.Equal(t, `}`, closing)
		}},
		// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > finalize > should finalize nested arrays with string continuation
		{"finalize nested arrays", "5f23f10a03bb", func(t *testing.T) {
			acc := NewGoogleJSONAccumulator()
			acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.recipe.steps[0]", StringValue: strPtr("Preheat"), WillContinue: boolPtr(true)}})
			acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.recipe.steps[0]", StringValue: strPtr(" oven.")}})
			acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.recipe.steps[1]", StringValue: strPtr("Cook.")}})
			finalJSON, _ := acc.Finalize()
			tree, err := decodeOrderedJSON([]byte(finalJSON))
			require.NoError(t, err)
			assert.Equal(t, map[string]interface{}{
				"recipe": map[string]interface{}{"steps": []interface{}{"Preheat oven.", "Cook."}},
			}, toPlainJSON(tree))
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}

// Go maps have no prototype: the "Object.prototype is not polluted" assertion
// of the two TS cases cannot be made and is trivially true. What is asserted is
// the other half, that the path segment is kept as an ordinary key.
func TestTSPortGoogleAccumulatorPrototypePollution(t *testing.T) {
	tests := []struct {
		name, path string
		want       map[string]interface{}
	}{
		// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > prototype pollution protection > should not pollute Object.prototype through __proto__ path segments
		{"proto", "$.__proto__.pollutedByGoogleAccumulatorTest", map[string]interface{}{
			"__proto__": map[string]interface{}{"pollutedByGoogleAccumulatorTest": "true"}}},
		// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > prototype pollution protection > should not pollute Object.prototype through constructor.prototype path segments
		{"constructor", "$.constructor.prototype.pollutedByGoogleConstructorTest", map[string]interface{}{
			"constructor": map[string]interface{}{"prototype": map[string]interface{}{"pollutedByGoogleConstructorTest": "true"}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			acc := NewGoogleJSONAccumulator()
			r := acc.ProcessPartialArgs([]PartialArg{{JSONPath: tc.path, StringValue: strPtr("true")}})
			assert.Equal(t, tc.want, r.CurrentJSON)
		})
	}
}

// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > array index bounds > should preserve dotted object key %s
func TestTSPortGoogleAccumulatorPreservesDottedObjectKeys(t *testing.T) {
	for _, key := range []string{"0", "3", "01", "-0", "1e0"} {
		t.Run(key, func(t *testing.T) {
			final, text := accumulateEach([]PartialArg{{JSONPath: "$.items." + key + ".name", StringValue: strPtr("a")}})
			assert.Equal(t, `{"items":{"`+key+`":{"name":"a"}}}`, final) // JSON.stringify({items:{[key]:{name:'a'}}})
			assert.Equal(t, final, text)
		})
	}
}

func TestTSPortGoogleAccumulatorArrayIndexBounds(t *testing.T) {
	null := func(path string) PartialArg { return PartialArg{JSONPath: path, HasNullValue: true} }
	num := func(path string, v float64) PartialArg { return PartialArg{JSONPath: path, NumberValue: &v} }
	str := func(path, v string) PartialArg { return PartialArg{JSONPath: path, StringValue: &v} }
	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > array index bounds > should skip an index that does not start a new array
	t.Run("not a new array", func(t *testing.T) {
		final, text := accumulateEach([]PartialArg{num("$.items[20000000]", 1)})
		assert.Equal(t, "{}", final)
		assert.Equal(t, "{}", text)
	})
	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > array index bounds > should skip an index that leaves a gap in an array
	t.Run("gap in array", func(t *testing.T) {
		final, text := accumulateEach([]PartialArg{str("$.items[0]", "a"), str("$.items[5]", "b"), str("$.items[1]", "c")})
		assert.Equal(t, `{"items":["a","c"]}`, final)
		assert.Equal(t, `{"items":["a","c"]}`, text)
	})
	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > array index bounds > should skip an index that does not start an array replacing null
	t.Run("replacing null", func(t *testing.T) {
		final, _ := accumulateEach([]PartialArg{null("$.items"), num("$.items[20000000]", 1), null("$.rows[0]"), num("$.rows[0][3000000]", 2)})
		assert.Less(t, len(final), 100)
	})
	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > array index bounds > should skip an index that leaves a gap in a nested array
	t.Run("gap in nested array", func(t *testing.T) {
		final, text := accumulateEach([]PartialArg{num("$.rows[0][0]", 1), num("$.rows[0][3000000]", 2), str("$.rows[2000000].name", "x")})
		assert.Equal(t, `{"rows":[[1]]}`, final)
		assert.Equal(t, `{"rows":[[1]]}`, text)
	})
}
