package gemini

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ported from ai/packages/google/src/google-json-accumulator.test.ts
// (TS `GoogleJSONAccumulator`, commits 5036db8/a2609df/cfca634).

func strPtr(s string) *string   { return &s }
func numPtr(f float64) *float64 { return &f }
func boolPtr(b bool) *bool      { return &b }

func TestGoogleJSONAccumulator_FlatPaths(t *testing.T) {
	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should accumulate a simple string arg with willContinue
	t.Run("simple string arg with willContinue", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr("Boston"), WillContinue: boolPtr(true)},
		})
		assert.Equal(t, map[string]interface{}{"location": "Boston"}, result.CurrentJSON)
		// No closing quote: the string is left "open" for the next
		// willContinue chunk (see emitLeaf).
		assert.Equal(t, `{"location":"Boston`, result.TextDelta)
	})

	t.Run("continue a string arg across multiple chunks", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr("Boston"), WillContinue: boolPtr(true)},
		})
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr(", MA")},
		})
		assert.Equal(t, map[string]interface{}{"location": "Boston, MA"}, result.CurrentJSON)
		assert.Equal(t, `, MA"`, result.TextDelta) // TS 9f108f8a57: the final chunk closes the string
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should accumulate a complete string arg (no willContinue)
	t.Run("complete string arg (no willContinue)", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr("Boston")},
		})
		assert.Equal(t, map[string]interface{}{"location": "Boston"}, result.CurrentJSON)
		assert.Equal(t, `{"location":"Boston"`, result.TextDelta)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should accumulate a number arg
	t.Run("number arg", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.brightness", NumberValue: numPtr(50)},
		})
		assert.Equal(t, map[string]interface{}{"brightness": float64(50)}, result.CurrentJSON)
		assert.Equal(t, `{"brightness":50`, result.TextDelta)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should accumulate a boolean arg
	t.Run("boolean arg", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.enabled", BoolValue: boolPtr(true)},
		})
		assert.Equal(t, map[string]interface{}{"enabled": true}, result.CurrentJSON)
		assert.Equal(t, `{"enabled":true`, result.TextDelta)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should accumulate a null arg
	t.Run("null arg", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.nickname", HasNullValue: true},
		})
		assert.Equal(t, map[string]interface{}{"nickname": nil}, result.CurrentJSON)
		assert.Equal(t, `{"nickname":null`, result.TextDelta)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should accumulate multiple args with commas between them
	t.Run("multiple args with commas between them", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		first := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.brightness", NumberValue: numPtr(50)},
		})
		assert.Equal(t, map[string]interface{}{"brightness": float64(50)}, first.CurrentJSON)
		assert.Equal(t, `{"brightness":50`, first.TextDelta)

		second := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.enabled", BoolValue: boolPtr(true)},
		})
		assert.Equal(t, map[string]interface{}{"brightness": float64(50), "enabled": true}, second.CurrentJSON)
		assert.Equal(t, `,"enabled":true`, second.TextDelta)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should accumulate multiple args in a single call
	t.Run("multiple args in a single call", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.brightness", NumberValue: numPtr(50)},
			{JSONPath: "$.enabled", BoolValue: boolPtr(false)},
			{JSONPath: "$.nickname", HasNullValue: true},
		})
		assert.Equal(t, map[string]interface{}{
			"brightness": float64(50),
			"enabled":    false,
			"nickname":   nil,
		}, result.CurrentJSON)
		assert.Equal(t, `{"brightness":50,"enabled":false,"nickname":null`, result.TextDelta)
	})

	t.Run("escape special characters in continued strings", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.query", StringValue: strPtr(`Boston "Lo`), WillContinue: boolPtr(true)},
		})
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.query", StringValue: strPtr(`gan"`)},
		})
		assert.Equal(t, map[string]interface{}{"query": `Boston "Logan"`}, result.CurrentJSON)
		assert.Equal(t, `gan\""`, result.TextDelta)
	})

	t.Run("skip args with empty jsonPath after stripping $. prefix", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.", StringValue: strPtr("ignored")},
		})
		assert.Equal(t, map[string]interface{}{}, result.CurrentJSON)
		assert.Equal(t, "", result.TextDelta)
	})

	t.Run("treat a value-less arg for a new path as an empty object", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.something"},
		})
		assert.Equal(t, map[string]interface{}{"something": map[string]interface{}{}}, result.CurrentJSON)
		assert.Equal(t, `{"something":{`, result.TextDelta)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > flat paths > should return empty textDelta for empty partialArgs array
	t.Run("empty textDelta for empty partialArgs slice", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{})
		assert.Equal(t, map[string]interface{}{}, result.CurrentJSON)
		assert.Equal(t, "", result.TextDelta)
	})
}

func TestGoogleJSONAccumulator_NestedPaths(t *testing.T) {
	t.Run("build nested object from dotted jsonPath", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.name", StringValue: strPtr("Lasagna")},
		})
		assert.Equal(t, map[string]interface{}{
			"recipe": map[string]interface{}{"name": "Lasagna"},
		}, result.CurrentJSON)
		assert.Equal(t, `{"recipe":{"name":"Lasagna"`, result.TextDelta)
	})

	t.Run("build nested object with array from indexed jsonPath", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		amount := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.ingredients[0].amount", StringValue: strPtr("16 oz")},
		})
		assert.Equal(t, `{"recipe":{"ingredients":[{"amount":"16 oz"`, amount.TextDelta)

		name := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.ingredients[0].name", StringValue: strPtr("Lasagna noodles")},
		})
		assert.Equal(t, `,"name":"Lasagna noodles"`, name.TextDelta)
		assert.Equal(t, map[string]interface{}{
			"recipe": map[string]interface{}{
				"ingredients": []interface{}{
					map[string]interface{}{"amount": "16 oz", "name": "Lasagna noodles"},
				},
			},
		}, name.CurrentJSON)
	})

	t.Run("accumulate multiple array elements across chunks", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		var deltas []string

		r := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.ingredients[0].amount", StringValue: strPtr("16 oz")},
		})
		deltas = append(deltas, r.TextDelta)

		r = acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.ingredients[0].name", StringValue: strPtr("Noodles")},
		})
		deltas = append(deltas, r.TextDelta)

		r = acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.ingredients[1].amount", StringValue: strPtr("1 lb")},
		})
		deltas = append(deltas, r.TextDelta)
		assert.Equal(t, `},{"amount":"1 lb"`, r.TextDelta)

		r = acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.ingredients[1].name", StringValue: strPtr("Beef")},
		})
		deltas = append(deltas, r.TextDelta)
		assert.Equal(t, `,"name":"Beef"`, r.TextDelta)

		finalJSON, closingDelta := acc.Finalize()
		deltas = append(deltas, closingDelta)

		joined := ""
		for _, d := range deltas {
			joined += d
		}
		assert.Equal(t, finalJSON, joined)
	})

	t.Run("handle string continuation on nested paths", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		start := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.steps[0]", StringValue: strPtr("Preheat oven"), WillContinue: boolPtr(true)},
		})
		assert.Equal(t, `{"recipe":{"steps":["Preheat oven`, start.TextDelta)

		cont := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.steps[0]", StringValue: strPtr(" to 375°F.")},
		})
		assert.Equal(t, ` to 375°F."`, cont.TextDelta)
		assert.Equal(t, map[string]interface{}{
			"recipe": map[string]interface{}{
				"steps": []interface{}{"Preheat oven to 375°F."},
			},
		}, cont.CurrentJSON)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > nested paths > should handle mixed nested and flat paths
	t.Run("mixed nested and flat paths", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		loc := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr("Boston")},
		})
		assert.Equal(t, `{"location":"Boston"`, loc.TextDelta)

		details := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.details.zip", StringValue: strPtr("02101")},
		})
		assert.Equal(t, `,"details":{"zip":"02101"`, details.TextDelta)
		assert.Equal(t, map[string]interface{}{
			"location": "Boston",
			"details":  map[string]interface{}{"zip": "02101"},
		}, details.CurrentJSON)

		finalJSON, closingDelta := acc.Finalize()
		assert.Equal(t, `}}`, closingDelta)
		assert.Equal(t, `{"location":"Boston","details":{"zip":"02101"}}`, finalJSON)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > nested paths > should handle array elements that are direct string values
	t.Run("array elements that are direct string values", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		first := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.steps[0]", StringValue: strPtr("Step one")},
		})
		assert.Equal(t, `{"steps":["Step one"`, first.TextDelta)

		second := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.steps[1]", StringValue: strPtr("Step two")},
		})
		assert.Equal(t, `,"Step two"`, second.TextDelta)
		assert.Equal(t, map[string]interface{}{
			"steps": []interface{}{"Step one", "Step two"},
		}, second.CurrentJSON)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > nested paths > should handle deeply nested paths
	t.Run("deeply nested paths", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		result := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.a.b.c.d", StringValue: strPtr("deep")},
		})
		assert.Equal(t, map[string]interface{}{"a": map[string]interface{}{"b": map[string]interface{}{"c": map[string]interface{}{"d": "deep"}}}}, result.CurrentJSON)
		assert.Equal(t, `{"a":{"b":{"c":{"d":"deep"`, result.TextDelta)

		finalJSON, closingDelta := acc.Finalize()
		assert.Equal(t, `}}}}`, closingDelta)
		assert.Equal(t, `{"a":{"b":{"c":{"d":"deep"}}}}`, finalJSON)
	})
}

func TestGoogleJSONAccumulator_Finalize(t *testing.T) {
	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > finalize > should produce closing delta for a continued string
	t.Run("closing delta for a continued string", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr("Boston"), WillContinue: boolPtr(true)},
		})
		finalJSON, closingDelta := acc.Finalize()
		assert.Equal(t, `"}`, closingDelta)
		assert.Equal(t, `{"location":"Boston"}`, finalJSON)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > finalize > should produce closing delta for a complete string
	t.Run("closing delta for a complete string", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr("Boston")},
		})
		finalJSON, closingDelta := acc.Finalize()
		assert.Equal(t, `}`, closingDelta)
		assert.Equal(t, `{"location":"Boston"}`, finalJSON)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > finalize > should produce closing delta for multiple args
	t.Run("closing delta for multiple args", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.brightness", NumberValue: numPtr(50)},
			{JSONPath: "$.enabled", BoolValue: boolPtr(true)},
		})
		finalJSON, closingDelta := acc.Finalize()
		assert.Equal(t, `}`, closingDelta)
		assert.Equal(t, `{"brightness":50,"enabled":true}`, finalJSON)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > finalize > should produce closing delta for continued string with continuation
	t.Run("closing delta for continued string with continuation", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr("Boston"), WillContinue: boolPtr(true)},
		})
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.location", StringValue: strPtr(", MA")},
		})
		finalJSON, closingDelta := acc.Finalize()
		// The final chunk already closed the string (TS 9f108f8a57).
		assert.Equal(t, `}`, closingDelta)
		assert.Equal(t, `{"location":"Boston, MA"}`, finalJSON)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > finalize > should handle empty accumulator
	t.Run("empty accumulator", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		finalJSON, closingDelta := acc.Finalize()
		assert.Equal(t, `{}`, closingDelta)
		assert.Equal(t, `{}`, finalJSON)
	})

	t.Run("finalize nested structure to proper JSON", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.ingredients[0].name", StringValue: strPtr("Noodles")},
		})
		acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.name", StringValue: strPtr("Lasagna")},
		})
		finalJSON, _ := acc.Finalize()

		tree, err := decodeOrderedJSON([]byte(finalJSON))
		require.NoError(t, err)
		assert.Equal(t, map[string]interface{}{
			"recipe": map[string]interface{}{
				"ingredients": []interface{}{
					map[string]interface{}{"name": "Noodles"},
				},
				"name": "Lasagna",
			},
		}, toPlainJSON(tree))
	})
}

func TestGoogleJSONAccumulator_ConcatenationInvariant(t *testing.T) {
	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > concatenation invariant > flat args: concatenated deltas + closingDelta === JSON.stringify
	t.Run("flat args", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		var deltas []string

		r := acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.brightness", NumberValue: numPtr(50)}})
		deltas = append(deltas, r.TextDelta)
		r = acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.enabled", BoolValue: boolPtr(true)}})
		deltas = append(deltas, r.TextDelta)
		r = acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.name", StringValue: strPtr("test")}})
		deltas = append(deltas, r.TextDelta)

		finalJSON, closingDelta := acc.Finalize()
		deltas = append(deltas, closingDelta)

		joined := ""
		for _, d := range deltas {
			joined += d
		}
		assert.Equal(t, finalJSON, joined)

		tree, err := decodeOrderedJSON([]byte(finalJSON))
		require.NoError(t, err)
		assert.Equal(t, map[string]interface{}{
			"brightness": float64(50),
			"enabled":    true,
			"name":       "test",
		}, toPlainJSON(tree))
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > concatenation invariant > nested args: concatenated deltas + closingDelta === JSON.stringify
	t.Run("nested args", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		var deltas []string

		steps := []PartialArg{
			{JSONPath: "$.recipe.ingredients[0].amount", StringValue: strPtr("16 oz")},
			{JSONPath: "$.recipe.ingredients[0].name", StringValue: strPtr("Noodles")},
			{JSONPath: "$.recipe.ingredients[1].amount", StringValue: strPtr("1 lb")},
			{JSONPath: "$.recipe.ingredients[1].name", StringValue: strPtr("Beef")},
			{JSONPath: "$.recipe.name", StringValue: strPtr("Lasagna")},
		}
		for _, s := range steps {
			r := acc.ProcessPartialArgs([]PartialArg{s})
			deltas = append(deltas, r.TextDelta)
		}

		r := acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.steps[0]", StringValue: strPtr("Preheat"), WillContinue: boolPtr(true)},
		})
		deltas = append(deltas, r.TextDelta)
		r = acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.steps[0]", StringValue: strPtr(" oven.")},
		})
		deltas = append(deltas, r.TextDelta)
		r = acc.ProcessPartialArgs([]PartialArg{
			{JSONPath: "$.recipe.steps[1]", StringValue: strPtr("Cook.")},
		})
		deltas = append(deltas, r.TextDelta)

		finalJSON, closingDelta := acc.Finalize()
		deltas = append(deltas, closingDelta)

		joined := ""
		for _, d := range deltas {
			joined += d
		}
		assert.Equal(t, finalJSON, joined)
		tree, err := decodeOrderedJSON([]byte(finalJSON))
		require.NoError(t, err)
		assert.Equal(t, map[string]interface{}{
			"recipe": map[string]interface{}{
				"ingredients": []interface{}{
					map[string]interface{}{"amount": "16 oz", "name": "Noodles"},
					map[string]interface{}{"amount": "1 lb", "name": "Beef"},
				},
				"name":  "Lasagna",
				"steps": []interface{}{"Preheat oven.", "Cook."},
			},
		}, toPlainJSON(tree))
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > concatenation invariant > willContinue strings: concatenated deltas + closingDelta === JSON.stringify
	t.Run("willContinue strings", func(t *testing.T) {
		acc := NewGoogleJSONAccumulator()
		var deltas []string

		r := acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.location", StringValue: strPtr("Bos"), WillContinue: boolPtr(true)}})
		deltas = append(deltas, r.TextDelta)
		r = acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.location", StringValue: strPtr("ton")}})
		deltas = append(deltas, r.TextDelta)
		r = acc.ProcessPartialArgs([]PartialArg{{JSONPath: "$.count", NumberValue: numPtr(42)}})
		deltas = append(deltas, r.TextDelta)

		finalJSON, closingDelta := acc.Finalize()
		deltas = append(deltas, closingDelta)

		joined := ""
		for _, d := range deltas {
			joined += d
		}
		assert.Equal(t, finalJSON, joined)
	})
}

func accumulateChunks(chunks [][]PartialArg) (text, finalJSON string) {
	acc := NewGoogleJSONAccumulator()
	var sb strings.Builder
	for _, c := range chunks {
		sb.WriteString(acc.ProcessPartialArgs(c).TextDelta)
	}
	final, closing := acc.Finalize()
	sb.WriteString(closing)
	return sb.String(), final
}

func TestGoogleJSONAccumulator_EmptyContainers(t *testing.T) {
	t.Run("keep empty arrays, empty objects, and nested empty arrays", func(t *testing.T) {
		text, final := accumulateChunks([][]PartialArg{
			{{JSONPath: "$.id", StringValue: strPtr("x")}},
			{{JSONPath: "$.emptyArr[]"}},
			{{JSONPath: "$.emptyObj"}},
			{{JSONPath: "$.emptyStr", StringValue: strPtr("")}},
			{{JSONPath: "$.nested.tags[]"}},
			{{JSONPath: "$.zero", NumberValue: numPtr(0)}},
			{{JSONPath: "$.no", BoolValue: boolPtr(false)}},
		})
		want := `{"id":"x","emptyArr":[],"emptyObj":{},"emptyStr":"","nested":{"tags":[]},"zero":0,"no":false}`
		assert.Equal(t, want, final)
		assert.Equal(t, want, text)
	})

	t.Run("keep an empty container as the last argument", func(t *testing.T) {
		text, final := accumulateChunks([][]PartialArg{
			{{JSONPath: "$.id", StringValue: strPtr("x"), WillContinue: boolPtr(true)}},
			{{JSONPath: "$.nested.tags[]"}},
		})
		assert.Equal(t, `{"id":"x","nested":{"tags":[]}}`, final)
		assert.Equal(t, final, text)
	})

	t.Run("ignore an array terminator after the array elements", func(t *testing.T) {
		text, final := accumulateChunks([][]PartialArg{
			{{JSONPath: "$.tables[0]", StringValue: strPtr("orders"), WillContinue: boolPtr(true)}},
			{{JSONPath: "$.tables[0]"}},
			{{JSONPath: "$.tables[1]", StringValue: strPtr("customers")}},
			{{JSONPath: "$.tables[]"}},
		})
		assert.Equal(t, `{"tables":["orders","customers"]}`, final)
		assert.Equal(t, final, text)
	})

	// TS: packages/google/src/google-json-accumulator.test.ts :: GoogleJSONAccumulator > empty containers > should ignore a string terminator
	t.Run("ignore a string terminator", func(t *testing.T) {
		text, final := accumulateChunks([][]PartialArg{
			{{JSONPath: "$.location", StringValue: strPtr("Boston"), WillContinue: boolPtr(true)}},
			{{JSONPath: "$.location"}},
		})
		assert.Equal(t, `{"location":"Boston"}`, final)
		assert.Equal(t, final, text)
	})

	t.Run("continue into an empty container when children follow", func(t *testing.T) {
		text, final := accumulateChunks([][]PartialArg{
			{{JSONPath: "$.recipe"}},
			{{JSONPath: "$.recipe.name", StringValue: strPtr("Lasagna")}},
			{{JSONPath: "$.recipe.steps[]"}},
			{{JSONPath: "$.recipe.steps[0]", StringValue: strPtr("Cook.")}},
		})
		assert.Equal(t, `{"recipe":{"name":"Lasagna","steps":["Cook."]}}`, final)
		assert.Equal(t, final, text)
	})

	t.Run("ignore value-less root paths", func(t *testing.T) {
		text, final := accumulateChunks([][]PartialArg{
			{{JSONPath: "$"}},
			{{JSONPath: "$[]"}},
			{{JSONPath: "$.id", StringValue: strPtr("x")}},
		})
		assert.Equal(t, `{"id":"x"}`, final)
		assert.Equal(t, final, text)
	})
}
