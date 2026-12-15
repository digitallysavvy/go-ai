package jsonparser

import (
	"encoding/json"
	"testing"
)

// Ports of packages/ai/src/util/fix-json.test.ts (ai@7.0.187). One table row per TS
// test; a row's pairs are that test's assertions in order (strictEqual of
// fixJson(input)). The TS doesNotThrow(JSON.parse) loop of the incomplete
// unicode escape case is json.Valid on each output.

func TestTSPortCore15_FixJSON(t *testing.T) {
	type pair struct{ in, want string }
	cases := []struct {
		name  string
		pairs []pair
		valid bool
	}{
		// TS: packages/ai/src/util/fix-json.test.ts :: should handle empty input
		{"should handle empty input", []pair{{"", ""}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: literals > should handle incomplete null
		{"literals > should handle incomplete null", []pair{{"nul", "null"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: literals > should handle incomplete true
		{"literals > should handle incomplete true", []pair{{"t", "true"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: literals > should handle incomplete false
		{"literals > should handle incomplete false", []pair{{"fals", "false"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: number > should handle incomplete numbers
		{"number > should handle incomplete numbers", []pair{{"12.", "12"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: number > should handle numbers with dot
		{"number > should handle numbers with dot", []pair{{"12.2", "12.2"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: number > should handle negative numbers
		{"number > should handle negative numbers", []pair{{"-12", "-12"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: number > should handle incomplete negative numbers
		{"number > should handle incomplete negative numbers", []pair{{"-", ""}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: number > should handle e-notation numbers
		{"number > should handle e-notation numbers", []pair{{"2.5e", "2.5"}, {"2.5e-", "2.5"}, {"2.5e3", "2.5e3"}, {"-2.5e3", "-2.5e3"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: number > should handle uppercase e-notation numbers
		{"number > should handle uppercase e-notation numbers", []pair{{"2.5E", "2.5"}, {"2.5E-", "2.5"}, {"2.5E3", "2.5E3"}, {"-2.5E3", "-2.5E3"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: number > should handle incomplete numbers #2
		{"number > should handle incomplete numbers #2", []pair{{"12.e", "12"}, {"12.34e", "12.34"}, {"5e", "5"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: string > should handle incomplete strings
		{"string > should handle incomplete strings", []pair{{"\"abc", "\"abc\""}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: string > should handle escape sequences
		{"string > should handle escape sequences", []pair{{"\"value with \\\"quoted\\\" text and \\\\ escape", "\"value with \\\"quoted\\\" text and \\\\ escape\""}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: string > should handle incomplete escape sequences
		{"string > should handle incomplete escape sequences", []pair{{"\"value with \\", "\"value with \""}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: string > should handle incomplete unicode escape sequences
		{"string > should handle incomplete unicode escape sequences", []pair{{"\"\\u", "\"\""}, {"\"\\u12", "\"\""}, {"\"text \\u00", "\"text \""}, {"{\"a\":\"\\u12", "{\"a\":\"\"}"}}, true},
		// TS: packages/ai/src/util/fix-json.test.ts :: string > should handle unicode characters
		{"string > should handle unicode characters", []pair{{"\"value with unicode <\"", "\"value with unicode <\""}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle incomplete array
		{"array > should handle incomplete array", []pair{{"[", "[]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle closing bracket after number in array
		{"array > should handle closing bracket after number in array", []pair{{"[[1], [2", "[[1], [2]]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle closing bracket after string in array
		{"array > should handle closing bracket after string in array", []pair{{"[[\"1\"], [\"2", "[[\"1\"], [\"2\"]]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle closing bracket after literal in array
		{"array > should handle closing bracket after literal in array", []pair{{"[[false], [nu", "[[false], [null]]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle closing bracket after array in array
		{"array > should handle closing bracket after array in array", []pair{{"[[[]], [[]", "[[[]], [[]]]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle closing bracket after object in array
		{"array > should handle closing bracket after object in array", []pair{{"[[{}], [{", "[[{}], [{}]]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle trailing comma
		{"array > should handle trailing comma", []pair{{"[1, ", "[1]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle closing array
		{"array > should handle closing array", []pair{{"[[], 123", "[[], 123]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: array > should handle incomplete negative number as first element
		{"array > should handle incomplete negative number as first element", []pair{{"[-", "[]"}, {"[ -", "[]"}, {"[[1], [-", "[[1], []]"}, {"{\"a\": [-", "{\"a\": []}"}, {"[-1", "[-1]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle keys without values
		{"object > should handle keys without values", []pair{{"{\"key\":", "{}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle closing brace after number in object
		{"object > should handle closing brace after number in object", []pair{{"{\"a\": {\"b\": 1}, \"c\": {\"d\": 2", "{\"a\": {\"b\": 1}, \"c\": {\"d\": 2}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle closing brace after string in object
		{"object > should handle closing brace after string in object", []pair{{"{\"a\": {\"b\": \"1\"}, \"c\": {\"d\": 2", "{\"a\": {\"b\": \"1\"}, \"c\": {\"d\": 2}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle closing brace after literal in object
		{"object > should handle closing brace after literal in object", []pair{{"{\"a\": {\"b\": false}, \"c\": {\"d\": 2", "{\"a\": {\"b\": false}, \"c\": {\"d\": 2}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle closing brace after array in object
		{"object > should handle closing brace after array in object", []pair{{"{\"a\": {\"b\": []}, \"c\": {\"d\": 2", "{\"a\": {\"b\": []}, \"c\": {\"d\": 2}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle closing brace after object in object
		{"object > should handle closing brace after object in object", []pair{{"{\"a\": {\"b\": {}}, \"c\": {\"d\": 2", "{\"a\": {\"b\": {}}, \"c\": {\"d\": 2}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle partial keys (first key)
		{"object > should handle partial keys (first key)", []pair{{"{\"ke", "{}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle partial keys (second key)
		{"object > should handle partial keys (second key)", []pair{{"{\"k1\": 1, \"k2", "{\"k1\": 1}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle partial keys with colon (second key)
		{"object > should handle partial keys with colon (second key)", []pair{{"{\"k1\": 1, \"k2\":", "{\"k1\": 1}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle trailing whitespace
		{"object > should handle trailing whitespace", []pair{{"{\"key\": \"value\"  ", "{\"key\": \"value\"}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: object > should handle closing after empty object
		{"object > should handle closing after empty object", []pair{{"{\"a\": {\"b\": {}", "{\"a\": {\"b\": {}}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle nested arrays with numbers
		{"nesting > should handle nested arrays with numbers", []pair{{"[1, [2, 3, [", "[1, [2, 3, []]]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle nested arrays with literals
		{"nesting > should handle nested arrays with literals", []pair{{"[false, [true, [", "[false, [true, []]]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle nested objects
		{"nesting > should handle nested objects", []pair{{"{\"key\": {\"subKey\":", "{\"key\": {}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle nested objects with numbers
		{"nesting > should handle nested objects with numbers", []pair{{"{\"key\": 123, \"key2\": {\"subKey\":", "{\"key\": 123, \"key2\": {}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle nested objects with literals
		{"nesting > should handle nested objects with literals", []pair{{"{\"key\": null, \"key2\": {\"subKey\":", "{\"key\": null, \"key2\": {}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle arrays within objects
		{"nesting > should handle arrays within objects", []pair{{"{\"key\": [1, 2, {", "{\"key\": [1, 2, {}]}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle objects within arrays
		{"nesting > should handle objects within arrays", []pair{{"[1, 2, {\"key\": \"value\",", "[1, 2, {\"key\": \"value\"}]"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle nested arrays and objects
		{"nesting > should handle nested arrays and objects", []pair{{"{\"a\": {\"b\": [\"c\", {\"d\": \"e\",", "{\"a\": {\"b\": [\"c\", {\"d\": \"e\"}]}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle deeply nested objects
		{"nesting > should handle deeply nested objects", []pair{{"{\"a\": {\"b\": {\"c\": {\"d\":", "{\"a\": {\"b\": {\"c\": {}}}}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: nesting > should handle potential nested arrays or objects
		{"nesting > should handle potential nested arrays or objects", []pair{{"{\"a\": 1, \"b\": [", "{\"a\": 1, \"b\": []}"}, {"{\"a\": 1, \"b\": {", "{\"a\": 1, \"b\": {}}"}, {"{\"a\": 1, \"b\": \"", "{\"a\": 1, \"b\": \"\"}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: regression > should handle complex nesting 1
		{"regression > should handle complex nesting 1", []pair{{"{\n  \"a\": [\n    {\n      \"a1\": \"v1\",\n      \"a2\": \"v2\",\n      \"a3\": \"v3\"\n    }\n  ],\n  \"b\": [\n    {\n      \"b1\": \"n", "{\n  \"a\": [\n    {\n      \"a1\": \"v1\",\n      \"a2\": \"v2\",\n      \"a3\": \"v3\"\n    }\n  ],\n  \"b\": [\n    {\n      \"b1\": \"n\"}]}"}}, false},
		// TS: packages/ai/src/util/fix-json.test.ts :: regression > should handle empty objects inside nested objects and arrays
		{"regression > should handle empty objects inside nested objects and arrays", []pair{{"{\"type\":\"div\",\"children\":[{\"type\":\"Card\",\"props\":{}", "{\"type\":\"div\",\"children\":[{\"type\":\"Card\",\"props\":{}}]}"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, p := range tc.pairs {
				got := FixJSON(p.in)
				if got != p.want {
					t.Errorf("FixJSON(%q) = %q, want %q", p.in, got, p.want)
				}
				if tc.valid && !json.Valid([]byte(got)) {
					t.Errorf("FixJSON(%q) = %q is not valid JSON", p.in, got)
				}
			}
		})
	}
}
