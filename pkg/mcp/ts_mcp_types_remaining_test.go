package mcp

import (
	"encoding/json"
	"reflect"
	"testing"
)

// tsParseCallToolResult is CallToolResultSchema.parse: decode, then the union
// validation the client applies.
func tsParseCallToolResult(raw string) (*CallToolResult, error) {
	var res CallToolResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return nil, err
	}
	if err := validateCallToolResult(&res); err != nil {
		return nil, err
	}
	return &res, nil
}

// tsRequireParsedAs asserts parse succeeds and the result serializes to want
// (TS toEqual on the parsed value; JSON object key order is not significant).
func tsRequireParsedAs(t *testing.T, raw, want string) {
	t.Helper()
	res, err := tsParseCallToolResult(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	gotJSON, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var got, wantV interface{}
	if err := json.Unmarshal(gotJSON, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantV); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wantV) {
		t.Fatalf("parsed = %s, want %s", gotJSON, want)
	}
}

// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > normalizes structured-only results with %s content
func TestTSCallToolResultNormalizesStructuredOnlyResults(t *testing.T) {
	for _, tc := range []struct{ name, value, text string }{
		{"object", `{"value":42}`, `{"value":42}`},
		{"array", `[1,"two",false]`, `[1,"two",false]`},
		{"string", `"result"`, `"result"`},
		{"number", `42`, `42`},
		{"boolean", `true`, `true`},
		{"null", `null`, `null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			textJSON, _ := json.Marshal(tc.text)
			tsRequireParsedAs(t, `{"structuredContent":`+tc.value+`}`,
				`{"content":[{"type":"text","text":`+string(textJSON)+`}],"structuredContent":`+tc.value+`,"isError":false}`)
		})
	}
}

// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > preserves structured-only error results
func TestTSCallToolResultPreservesStructuredOnlyErrorResults(t *testing.T) {
	tsRequireParsedAs(t, `{"structuredContent":{"code":"NOT_FOUND"},"isError":true}`,
		`{"content":[{"type":"text","text":"{\"code\":\"NOT_FOUND\"}"}],"structuredContent":{"code":"NOT_FOUND"},"isError":true}`)
}

// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > preserves results that already contain content
func TestTSCallToolResultPreservesResultsThatAlreadyContainContent(t *testing.T) {
	tsRequireParsedAs(t, `{"content":[{"type":"text","text":"Existing content"}],"structuredContent":{"value":42}}`,
		`{"content":[{"type":"text","text":"Existing content"}],"structuredContent":{"value":42},"isError":false}`)
}

// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > rejects results without content, structuredContent, or toolResult
func TestTSCallToolResultRejectsResultsWithoutContentStructuredContentOrToolResult(t *testing.T) {
	// TS rows {}, {_meta: {}}, {value: 42}, {toolResult: undefined}; an
	// undefined member is an absent key in JSON, so the last row is {}.
	for _, raw := range []string{`{}`, `{"_meta":{}}`, `{"value":42}`} {
		t.Run(raw, func(t *testing.T) {
			if res, err := tsParseCallToolResult(raw); err == nil {
				t.Fatalf("%s accepted: %#v", raw, res)
			}
		})
	}
}

// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > accepts legacy toolResult responses
func TestTSCallToolResultAcceptsLegacyToolResultResponses(t *testing.T) {
	tsRequireParsedAs(t, `{"toolResult":{"value":42}}`, `{"toolResult":{"value":42}}`)
}

// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > rejects malformed known content types
func TestTSCallToolResultRejectsMalformedKnownContentTypes(t *testing.T) {
	for _, raw := range []string{
		`{"content":[{"type":"text"}]}`,
		`{"content":[{"type":"image","data":"not-base64","mimeType":"image/png"}]}`,
	} {
		t.Run(raw, func(t *testing.T) {
			if res, err := tsParseCallToolResult(raw); err == nil {
				t.Fatalf("%s accepted: %#v", raw, res)
			}
		})
	}
}

// TS: packages/mcp/src/tool/types.test.ts :: CallToolResultSchema > rejects cyclic structured content
func TestTSCallToolResultRejectsCyclicStructuredContent(t *testing.T) {
	// Go cannot decode a cycle from JSON; the cyclic value is built in Go and
	// serializing the result returns a cycle error (standing ruling) instead
	// of recursing forever.
	cyclic := map[string]interface{}{}
	cyclic["self"] = cyclic
	res := CallToolResult{StructuredContent: cyclic}
	if _, err := json.Marshal(res); err == nil {
		t.Fatal("a cyclic structuredContent was serialized without an error")
	}
}
