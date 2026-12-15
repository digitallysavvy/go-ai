package jsonparser

import (
	"reflect"
	"testing"
)

// Ports of packages/ai/src/util/parse-partial-json.test.ts (ai@7.0.187). The TS
// file mocks safeParseJSON and fixJson and asserts the calls; Go has no
// injectable collaborators, so these run the real parser and repairer on the
// TS inputs and assert the TS result (value and state). The mock call
// assertions (toHaveBeenCalledWith) are therefore not made.
func TestTSPortCore15_ParsePartialJSON(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantValue interface{}
		wantState ParseState
	}{
		// TS: packages/ai/src/util/parse-partial-json.test.ts :: parsePartialJson > should parse valid JSON
		{"should parse valid JSON", `{"key": "value"}`, map[string]interface{}{"key": "value"}, ParseStateSuccessful},
		// TS: packages/ai/src/util/parse-partial-json.test.ts :: parsePartialJson > should repair and parse partial JSON
		{"should repair and parse partial JSON", `{"key": "value"`, map[string]interface{}{"key": "value"}, ParseStateRepaired},
		// TS: packages/ai/src/util/parse-partial-json.test.ts :: parsePartialJson > should handle invalid JSON that cannot be repaired
		{"should handle invalid JSON that cannot be repaired", `not json at all`, nil, ParseStateFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParsePartialJSON(tc.input)
			if got.State != tc.wantState {
				t.Errorf("state = %q, want %q", got.State, tc.wantState)
			}
			if !reflect.DeepEqual(got.Value, tc.wantValue) {
				t.Errorf("value = %#v, want %#v", got.Value, tc.wantValue)
			}
			if tc.wantState == ParseStateFailed && got.Error == nil {
				t.Errorf("a failed parse carries its error")
			}
		})
	}
}
