package mcp

import (
	"encoding/json"
	"testing"
)

// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > rejects non-JSON structured content
//
// TS feeds undefined, BigInt(1), NaN and Infinity. Go decodes server JSON, which
// has no BigInt; undefined is an absent member and NaN / Infinity are not JSON
// numbers. The BigInt variant has no Go form.
func TestTSCallToolResultRejectsNonJSONStructuredContent(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"undefined", `{}`},
		{"NaN", `{"structuredContent":NaN}`},
		{"Infinity", `{"structuredContent":Infinity}`},
	} {
		// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > rejects non-JSON structured content
		t.Run(tc.name, func(t *testing.T) {
			var res CallToolResult
			err := json.Unmarshal([]byte(tc.body), &res)
			if err == nil {
				err = validateCallToolResult(&res)
			}
			if err == nil {
				t.Fatalf("%s was accepted as a CallToolResult: %#v", tc.body, res)
			}
		})
	}
}
